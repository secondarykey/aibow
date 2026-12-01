package cli

// run.go: 会話の仕組みを組み立て、1回送信し、結果を書く(決定事項 10〜14・16・17)。

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
	"uuid"

	"github.com/secondarykey/aibow"
	"github.com/secondarykey/aibow/log"
	"github.com/secondarykey/aibow/mcp/client"
	"github.com/secondarykey/aibow/models"
	"github.com/secondarykey/aibow/store/remote"
	"github.com/secondarykey/aibow/tool"
	"github.com/secondarykey/aibow/ui"
)

// deps は、aibow-server に頼むもの。本物は api/client と store/remote(Run)、テストでは偽物。
type deps struct {
	gen    aibow.Generator
	loader aibow.ModelLoader // nil なら会話のモデルを読み直さない
	store  aibow.Store
	// models は、--model の名前から使えるモデルを探すための一覧(nil なら名前をそのまま ID として使う)
	models func() ([]models.Entry, error)
}

// Run は aibow-cli を1回動かし、終了コードを返す。
func Run(ctx context.Context, a Args, env Env) int {
	if a.Help {
		fmt.Fprint(env.Stdout, Usage)
		return ExitOK
	}
	if a.Version {
		fmt.Fprintln(env.Stdout, "aibow-cli", env.Version)
		return ExitOK
	}
	t, err := resolveServer(a, env)
	if err != nil {
		return env.fail(err)
	}
	c, err := newClient(t)
	if err != nil {
		return env.fail(err)
	}
	// 生成の係は、サーバーモードの画面のアプリと同じく api/client そのもの(決定事項 17)
	d := deps{gen: c, loader: c, store: remote.New(c), models: func() ([]models.Entry, error) {
		l, err := c.Models()
		return l.Models, err
	}}
	return run(ctx, a, env, d)
}

// fail は、エラーを標準エラーに1行書き、終了コードを返す(引数の誤りなら 2、ほかは 1)。
func (e Env) fail(err error) int {
	e.errorf("%s", oneLine(err.Error()))
	if IsUsage(err) {
		return ExitUsage
	}
	return ExitError
}

// oneLine は、エラーの文を1行にする(呼ぶ側が標準エラーを行で読めるように)。
func oneLine(s string) string {
	return strings.Join(strings.Fields(strings.ReplaceAll(s, "\n", " ")), " ")
}

// 新しい会話の既定の初期値(aibow-server にまだ値が無いときだけ使う)。画面のアプリの環境変数の既定と同じ値
var initialApp = ui.InitialAppSettings(ui.InitialValues{GPULayers: 999, PresencePenalty: 1.5, HistoryTokens: 8192, ReplyTokens: 8192})

func run(ctx context.Context, a Args, env Env, d deps) int {
	prompt, err := readPrompt(a, env.Stdin)
	if err != nil {
		return env.fail(err)
	}
	configs, err := loadMCPConfigs(a.MCPConfigs)
	if err != nil {
		return env.fail(err)
	}
	servers := slices.Sorted(maps.Keys(configs))
	rules := resolveTools(a, servers, func(msg string) { env.errorf("%s", msg) })
	dirs, err := folders(a.AddDirs, rules.writes(), env.Cwd)
	if err != nil {
		return env.fail(err)
	}

	st := d.store
	if a.NoSave {
		st = newMemConvs(st) // 会話だけメモリに置く(決定事項 16)
	}
	app, notes, err := aibow.LoadAppSettings(ctx, st, initialApp)
	if err != nil {
		return env.fail(fmt.Errorf("aibow-server から設定を読めません: %w", err))
	}
	logNotes(notes)

	cs := aibow.NewConversations(st, d.gen, app)
	// 組み込みのツールは、画面のアプリと同じく aibow の中の自作の MCP サーバー越しに呼ぶ(0007 の 5-4)
	local := client.NewLocal(client.Options{Version: env.Version, Fetch: &tool.FetchOptions{Version: env.Version}})
	defer local.Close()
	cs.SetLocalTools(local)
	if len(configs) > 0 {
		mgr := client.New(configs, client.Options{Version: env.Version})
		defer mgr.Close() // 起動した MCP のサーバーを、子プロセスまで止める
		cs.SetRemoteTools(mgr)
	}
	if d.loader != nil {
		cs.SetModelLoader(d.loader)
	}
	cs.SetFixedTools(&aibow.FixedTools{Folders: dirs, Servers: servers, Policy: rules.policy})
	logTools(dirs, servers, rules)
	notes, err = cs.PrepareProfiles(ctx)
	if err != nil {
		return env.fail(err)
	}
	logNotes(notes)

	conv, err := openConversation(ctx, cs, st, a, d)
	if err != nil {
		return env.fail(err)
	}
	out := newOutput(a, env.Stdout)
	cs.Send(ctx, conv.ID, prompt, nil, func(ev aibow.ChatEvent) {
		if ev.Type == "confirm" && ev.Confirm != nil {
			// 見せるツールは全部「確認しない」なので来ないはず。来たら断って続ける(聞いても答える人がいない。決定事項 8)
			log.Warnf("ツール %s の確認を求められたので、断りました(非対話のため)", ev.Confirm.Call.Name)
			if err := cs.Confirm(ctx, conv.ID, ev.Confirm.ID, false, "非対話のため実行していません"); err != nil {
				log.Warn(err.Error())
			}
		}
		if ev.Type == "notice" || ev.Type == "model_loading" || ev.Type == "model" {
			log.Info(ev.Text)
		}
		out.event(ev)
	})
	if !a.NoSave {
		out.result.ConversationID = conv.ID.String()
	}
	return out.finish(env)
}

// readPrompt は依頼の文。標準入力から読むときは最後まで読む。空ならエラー。
func readPrompt(a Args, stdin io.Reader) (string, error) {
	text := a.Prompt
	if a.PromptStdin {
		if stdin == nil {
			return "", usagef("依頼の文がありません(-p <文> で渡すか、標準入力に書いてください)")
		}
		data, err := io.ReadAll(stdin)
		if err != nil {
			return "", fmt.Errorf("標準入力を読めません: %w", err)
		}
		text = string(data)
	}
	if strings.TrimSpace(text) == "" {
		return "", usagef("依頼の文がありません(-p <文> で渡すか、標準入力に書いてください)")
	}
	return text, nil
}

// openConversation は、送る先の会話を決める。--resume ならその会話、無ければ新しい会話(--profile のプロファイルから)。
// --model・--system-prompt・--append-system-prompt・--no-thinking があれば、その会話の設定を書き換える(決定事項 12・14)。
func openConversation(ctx context.Context, cs *aibow.Conversations, st aibow.Store, a Args, d deps) (aibow.Conversation, error) {
	var conv aibow.Conversation
	var err error
	if a.Resume != (uuid.UUID{}) {
		conv, err = cs.GetOnly(ctx, a.Resume)
		if errors.Is(err, aibow.ErrNotFound) {
			// ほかの人の会話・共有された会話(読むだけ)も、自分の会話の読み方では見えないので、ここに来る(決定事項 14)
			return conv, fmt.Errorf("続ける会話 %s が見つかりません(続けられるのは、自分の会話だけです)", a.Resume)
		}
		if err != nil {
			return conv, fmt.Errorf("続ける会話 %s を読めません: %w", a.Resume, err)
		}
	} else {
		profile, err := findProfile(ctx, st, a.Profile)
		if err != nil {
			return conv, err
		}
		if conv, err = cs.CreateIn(ctx, profile, nil); err != nil {
			return conv, err
		}
	}
	set, changed, err := overrideSettings(conv.Settings, a, d)
	if err != nil {
		return conv, err
	}
	if changed {
		if err := cs.UpdateSettings(ctx, conv.ID, set); err != nil {
			return conv, fmt.Errorf("会話の設定を変えられません: %w", err)
		}
	}
	log.Infof("会話 %s に送ります(%s。モデル %s)", conv.ID, map[bool]string{true: "続き", false: "新しい会話"}[a.Resume != (uuid.UUID{})], set.Model)
	return conv, nil
}

// findProfile は、--profile の名前のプロファイル(配られたものも)。名前が空ならゼロ(新しい会話で最初に選ばれるプロファイル)。
func findProfile(ctx context.Context, st aibow.Store, name string) (uuid.UUID, error) {
	if name == "" {
		return uuid.UUID{}, nil
	}
	list, err := st.ListProfiles(ctx)
	if err != nil {
		return uuid.UUID{}, fmt.Errorf("プロファイルの一覧を読めません: %w", err)
	}
	var names []string
	for _, p := range list {
		if p.Archived {
			continue
		}
		if p.Name == name {
			return p.ID, nil
		}
		names = append(names, p.Name)
	}
	return uuid.UUID{}, fmt.Errorf("プロファイル「%s」がありません(使えるもの: %s)", name, strings.Join(names, "・"))
}

// overrideSettings は、引数で会話の設定を変える。変えたら changed。
func overrideSettings(set aibow.ConversationSettings, a Args, d deps) (aibow.ConversationSettings, bool, error) {
	before := set.System + "\x00" + set.Model + fmt.Sprint(set.Think)
	if a.Model != "" {
		id, err := modelID(a.Model, d.models)
		if err != nil {
			return set, false, err
		}
		set.Model = id
	}
	if a.SystemSet {
		set.System = a.SystemPrompt
	}
	if add := a.AppendSystemPrompt; add != "" && !strings.HasSuffix(set.System, add) {
		// 続けるたびに同じ文を足して長くならないよう、もう後ろにあれば足さない
		set.System = strings.TrimRight(set.System+"\n\n"+add, "\n")
		set.System = strings.TrimLeft(set.System, "\n")
	}
	if a.NoThinking {
		set.Think = false
	}
	return set, before != set.System+"\x00"+set.Model+fmt.Sprint(set.Think), nil
}

// modelID は --model の名前を、使えるモデルの ID にする。ID・画面に出す名前・Ollama の名前(ollama: を省いたもの)のどれでもよい。
func modelID(name string, list func() ([]models.Entry, error)) (string, error) {
	if list == nil {
		return name, nil
	}
	entries, err := list()
	if err != nil {
		return "", fmt.Errorf("aibow-server のモデルの一覧を読めません: %w", err)
	}
	var ids []string
	for _, e := range entries {
		if e.ID == name || e.Name == name || e.ID == "ollama:"+name || e.ID == "file:"+name {
			return e.ID, nil
		}
		ids = append(ids, e.ID)
	}
	return "", fmt.Errorf("モデル %s は aibow-server にありません(使えるもの: %s)", name, strings.Join(ids, "・"))
}

func logNotes(notes []string) {
	for _, n := range notes {
		log.Info(n)
	}
}

// logTools は、その回に使うツールの決まりをログに残す(何を許して動かしたかを、あとから追えるように)。
func logTools(dirs []tool.Folder, servers []string, r toolRules) {
	var ds []string
	for _, f := range dirs {
		mode := "読むだけ"
		if f.Writable {
			mode = "書ける"
		}
		ds = append(ds, fmt.Sprintf("%s(%s。%s)", f.Name, f.Path, mode))
	}
	allowed := "組み込みの読むだけのツール"
	if !r.defaults {
		allowed = strings.Join(slices.Concat(slices.Sorted(maps.Keys(r.builtin)), slices.Sorted(maps.Keys(r.servers)), slices.Sorted(maps.Keys(r.mcpTools))), "・")
	}
	log.Infof("フォルダ: %s / MCP のサーバー: %s / 確認せずに使うツール: %s",
		strings.Join(ds, "・"), strings.Join(append([]string{}, servers...), "・"), allowed)
}
