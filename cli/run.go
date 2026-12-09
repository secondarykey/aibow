package cli

// run.go: 会話の仕組みを組み立て、1回送信し、結果を書く(決定事項 10〜14・16・17)。

import (
	"context"
	"errors"
	"fmt"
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
	// server はつなぎ先(待っている間の様子に出す。空なら出さない)
	server string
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
	if a.NoArgs && env.StdinTerminal {
		// 端末から引数なしで起動した:標準入力は待たず、使い方を出す(起動してから打ち込む使い方はしない。prompt.go)
		fmt.Fprint(env.Stderr, Usage)
		return ExitUsage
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
	d := deps{gen: c, loader: c, store: remote.New(c), server: c.URL(), models: func() ([]models.Entry, error) {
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
	if a.ListProfiles || a.ListModels {
		return listItems(ctx, a, env, d) // 一覧を出して終わる(0075。依頼の文は読まない)
	}
	prompt, err := readPrompt(a, env)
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
	cs.SetFixedTools(&aibow.FixedTools{Folders: dirs, Servers: servers, Policy: rules.policy, Commands: rules.commands})
	// 作った会話に aibow-cli の印を付ける(0074)。ツールはその回の引数で決めるので、画面で開いても同じには続かないことを画面が知らせる
	cs.SetOrigin(aibow.OriginCLI)
	logTools(dirs, servers, rules)
	notes, err = cs.PrepareProfiles(ctx)
	if err != nil {
		return env.fail(err)
	}
	logNotes(notes)

	conv, err := openConversation(ctx, cs, st, a, env, d)
	if err != nil {
		return env.fail(err)
	}
	if !a.NoSave {
		// 次の --continue で続けられるよう、このフォルダの最後の会話として覚える(返事がエラーでも、会話は残っているので覚える)
		rememberConversation(env.SessionsPath, env.Cwd, d.server, conv.ID)
	}
	out := newOutput(a, env.Stdout)
	prog := newProgress(env)
	prog.started(d.server)
	cs.Send(ctx, conv.ID, prompt, nil, func(ev aibow.ChatEvent) {
		prog.event(ev)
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

// openConversation は、送る先の会話を決める。--resume ならその会話、--continue ならこのフォルダで最後に残した会話、
// 無ければ新しい会話(--profile のプロファイルから)。
// --model・--system-prompt・--append-system-prompt・--no-thinking があれば、その会話の設定を書き換える(決定事項 12・14)。
func openConversation(ctx context.Context, cs *aibow.Conversations, st aibow.Store, a Args, env Env, d deps) (aibow.Conversation, error) {
	var conv aibow.Conversation
	var err error
	resumed := a.Resume != (uuid.UUID{})
	if a.Continue {
		conv, resumed, err = continueConversation(ctx, cs, env, d)
		if err != nil {
			return conv, err
		}
	}
	if a.Resume != (uuid.UUID{}) {
		conv, err = cs.GetOnly(ctx, a.Resume)
		if errors.Is(err, aibow.ErrNotFound) {
			// ほかの人の会話・共有された会話(読むだけ)も、自分の会話の読み方では見えないので、ここに来る(決定事項 14)
			return conv, fmt.Errorf("続ける会話 %s が見つかりません(続けられるのは、自分の会話だけです)", a.Resume)
		}
		if err != nil {
			return conv, fmt.Errorf("続ける会話 %s を読めません: %w", a.Resume, err)
		}
	} else if !resumed {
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
	log.Infof("会話 %s に送ります(%s。モデル %s)", conv.ID, map[bool]string{true: "続き", false: "新しい会話"}[resumed], set.Model)
	return conv, nil
}

// continueConversation は、このフォルダで最後に残した会話を読む(--continue)。覚えていない・もう無いなら ok=false(新しい会話で始める)。
// 消された会話・ほかの人の会話(鍵を替えた)も、自分の会話の読み方では見えないので、新しい会話にする(2026-12-01、ユーザーと決めた)。
func continueConversation(ctx context.Context, cs *aibow.Conversations, env Env, d deps) (aibow.Conversation, bool, error) {
	id, ok := lastConversation(env.SessionsPath, env.Cwd, d.server)
	if !ok {
		log.Infof("このフォルダ(%s)で続ける会話が無いので、新しい会話で始めます", env.Cwd)
		return aibow.Conversation{}, false, nil
	}
	conv, err := cs.GetOnly(ctx, id)
	if errors.Is(err, aibow.ErrNotFound) {
		log.Infof("このフォルダで最後に使った会話 %s が見つからないので(削除された・ほかの利用者の会話)、新しい会話で始めます", id)
		return aibow.Conversation{}, false, nil
	}
	if err != nil {
		return conv, false, fmt.Errorf("続ける会話 %s を読めません: %w", id, err)
	}
	return conv, true, nil
}

// findProfile は、--profile のプロファイル(配られたものも)。名前か ID で選ぶ(ID は 0075)。名前が空ならゼロ(新しい会話で最初に選ばれるプロファイル)。
// 自分のものと配られたものは同じ名前になり得る(0018 の決定事項 22)ので、名前が2つ以上に当たったら黙って選ばずに止め、ID を挙げる(0075 の決定事項 3)。
func findProfile(ctx context.Context, st aibow.Store, name string) (uuid.UUID, error) {
	if name == "" {
		return uuid.UUID{}, nil
	}
	list, err := selectableProfiles(ctx, st)
	if err != nil {
		return uuid.UUID{}, err
	}
	if id, err := uuid.Parse(strings.TrimSpace(name)); err == nil {
		for _, p := range list {
			if p.ID == id {
				return p.ID, nil
			}
		}
		return uuid.UUID{}, fmt.Errorf("ID が %s のプロファイルはありません(アーカイブしたもの・配布が止まったものは選べません。使えるものは aibow-cli --list-profiles で出します)", id)
	}
	var hits, names []string
	var found uuid.UUID
	for _, p := range list {
		names = append(names, p.Name)
		if p.Name == name {
			found = p.ID
			hits = append(hits, profileKind(p)+": "+p.ID.String())
		}
	}
	switch len(hits) {
	case 1:
		return found, nil
	case 0:
		return uuid.UUID{}, fmt.Errorf("プロファイル「%s」がありません(使えるもの: %s)", name, strings.Join(names, "・"))
	}
	return uuid.UUID{}, fmt.Errorf("プロファイル「%s」が %d つあります。--profile に ID を書いてください(%s)", name, len(hits), strings.Join(hits, "・"))
}

// selectableProfiles は、新しい会話で選べるプロファイル(アーカイブしたもの・配布が止まったものを除く。0075 の決定事項 4)。作った順。
func selectableProfiles(ctx context.Context, st aibow.Store) ([]aibow.Profile, error) {
	list, err := st.ListProfiles(ctx)
	if err != nil {
		return nil, fmt.Errorf("プロファイルの一覧を読めません: %w", err)
	}
	return slices.DeleteFunc(list, func(p aibow.Profile) bool { return p.Archived || p.Withdrawn }), nil
}

// profileKind は、プロファイルのまとまり(新しい会話の画面と同じく、自分のものと配布されたものに分ける)。
func profileKind(p aibow.Profile) string {
	if p.Share != aibow.ShareNone {
		return "配布"
	}
	return "自分"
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
		var cmds []string
		for _, c := range r.commands {
			cmds = append(cmds, "run_command("+c+")") // run_command のうち、頭が当たるコマンドだけ(0076)
		}
		allowed = strings.Join(slices.Concat(slices.Sorted(maps.Keys(r.builtin)), cmds, slices.Sorted(maps.Keys(r.servers)), slices.Sorted(maps.Keys(r.mcpTools))), "・")
	}
	log.Infof("フォルダ: %s / MCP のサーバー: %s / 確認せずに使うツール: %s",
		strings.Join(ds, "・"), strings.Join(append([]string{}, servers...), "・"), allowed)
}
