package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/secondarykey/aibow"
	"github.com/secondarykey/aibow/auth"
	"github.com/secondarykey/aibow/engine"
	"github.com/secondarykey/aibow/format"
	"github.com/secondarykey/aibow/mcp/server"
	"github.com/secondarykey/aibow/models"
	"github.com/secondarykey/aibow/store"
	"github.com/secondarykey/aibow/tool"
)

// fakeGen は aibow-server の生成の代わり。replies を呼ばれた順に返す(尽きたら最後のものを返し続ける)。
type fakeGen struct {
	replies []format.Output
	prompts []format.Prompt
}

func (g *fakeGen) Generate(_ context.Context, p format.Prompt, _ engine.GenerateOptions,
	_ func(string), onThinking, onContent func(string)) (format.Output, engine.GenerateStats, error) {
	g.prompts = append(g.prompts, p)
	out := g.replies[min(len(g.prompts), len(g.replies))-1]
	if out.Thinking != "" {
		onThinking(out.Thinking)
	}
	if out.Content != "" {
		onContent(out.Content)
	}
	return out, engine.GenerateStats{PromptTokens: 10, GenTokens: 3, StopReason: "eos"}, nil
}
func (g *fakeGen) CountTokens(format.Prompt) (int, error) { return 10, nil }
func (g *fakeGen) EnsureContextSize(int) (bool, error)    { return false, nil }
func (g *fakeGen) Info() *engine.ModelInfo {
	return &engine.ModelInfo{ID: "file:fake", Name: "fake-model", Arch: "qwen35", Format: format.For("qwen35").Name()}
}

// toolNames は、生成 i 回目にモデルに見せたツールの名前。
func (g *fakeGen) toolNames(i int) []string {
	var names []string
	for _, d := range g.prompts[i].Tools {
		names = append(names, d.Name)
	}
	return names
}

func call(name string, kv ...string) format.ToolCall {
	c := format.ToolCall{Call: tool.Call{Name: name}}
	for i := 0; i+1 < len(kv); i += 2 {
		c.Args = append(c.Args, tool.Arg{Name: kv[i], Value: kv[i+1]})
	}
	return c
}

// harness は、aibow-server の代わりの保存先(server.db と同じ SQLite)と利用者。
type harness struct {
	st    *store.SQLite
	ctx   context.Context // 利用者 alice として呼ぶ(aibow-server が鍵から決める利用者の代わり)
	gen   *fakeGen
	cwd   string
	stdin string
	// stderrTerminal は、標準エラーを端末として動かすか(待っている間の様子を出す)
	stderrTerminal bool
	// sessions は、--continue の最後の会話を覚えるファイル
	sessions string
	// models は aibow-server のモデルの一覧の代わり(nil なら --model の名前をそのまま ID にする)
	models func() ([]models.Entry, error)
}

func newHarness(t *testing.T, replies ...format.Output) *harness {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "server.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return &harness{st: st, ctx: addUser(t, st, "alice"), gen: &fakeGen{replies: replies}, cwd: t.TempDir(),
		sessions: filepath.Join(t.TempDir(), "cli-sessions.json")}
}

func addUser(t *testing.T, st *store.SQLite, name string) context.Context {
	t.Helper()
	now := time.Now()
	u := auth.User{ID: uuid.NewV7(), Name: name, CreatedAt: now, UpdatedAt: now}
	if err := st.CreateUser(context.Background(), u); err != nil {
		t.Fatal(err)
	}
	return aibow.WithUser(context.Background(), u.ID)
}

// run は aibow-cli を引数 argv で動かし、終了コードと標準出力・標準エラーを返す。
func (h *harness) run(t *testing.T, argv ...string) (int, string, string) {
	t.Helper()
	var out, errb bytes.Buffer
	env := Env{Stdin: strings.NewReader(h.stdin), Stdout: &out, Stderr: &errb, Cwd: h.cwd, Version: "test",
		Getenv: func(string) string { return "" }, SessionsPath: h.sessions}
	a, err := Parse(argv)
	if err != nil {
		return env.fail(err), out.String(), errb.String()
	}
	env.StderrTerminal = h.stderrTerminal
	code := run(h.ctx, a, env, deps{gen: h.gen, store: h.st, server: "http://127.0.0.1:8089", models: h.models})
	return code, out.String(), errb.String()
}

func (h *harness) conversations(t *testing.T) []aibow.Conversation {
	t.Helper()
	list, err := h.st.ListConversations(h.ctx)
	if err != nil {
		t.Fatal(err)
	}
	return list
}

// text の出力:答えだけを書き、終了コード 0。会話は既定で残る(題は依頼の文から。完了の条件 7・7-2)
func TestRunText(t *testing.T) {
	h := newHarness(t, format.Output{Thinking: "考え中", Content: "こんにちは"})
	code, out, errs := h.run(t, "-p", "あいさつして")
	if code != ExitOK || out != "こんにちは\n" || errs != "" {
		t.Fatalf("code=%d out=%q err=%q", code, out, errs)
	}
	list := h.conversations(t)
	if len(list) != 1 || list[0].Title == "" {
		t.Fatalf("会話が残っていません: %+v", list)
	}
	// --no-save なら何も残らない
	if code, _, _ := h.run(t, "-p", "もう一度", "--no-save"); code != ExitOK {
		t.Fatalf("--no-save: %d", code)
	}
	if got := h.conversations(t); len(got) != 1 {
		t.Errorf("--no-save で会話が増えました: %d", len(got))
	}
}

// 標準入力から依頼を読む
func TestRunStdin(t *testing.T) {
	h := newHarness(t, format.Output{Content: "読みました"})
	h.stdin = "長い依頼\n2行目\n"
	if code, out, _ := h.run(t, "-p"); code != ExitOK || out != "読みました\n" {
		t.Fatalf("code=%d out=%q", code, out)
	}
	if got := h.gen.prompts[0].Messages; !strings.Contains(got[len(got)-1].Content, "2行目") {
		t.Errorf("標準入力の文が渡っていません: %+v", got[len(got)-1])
	}
	h.stdin = "  \n"
	if code, _, _ := h.run(t, "-p", "-"); code != ExitUsage {
		t.Errorf("空の依頼は引数の誤り: %d", code)
	}
}

// json の出力:答え・会話の ID・使用量・ツールの回数・止まった理由。--no-save なら会話の ID は空(完了の条件 7)
func TestRunJSON(t *testing.T) {
	h := newHarness(t,
		format.Output{ToolCalls: []format.ToolCall{call("get_current_time")}},
		format.Output{Content: "今は昼です"})
	code, out, _ := h.run(t, "-p", "今何時?", "--allowedTools", "get_current_time", "--output-format", "json")
	if code != ExitOK {
		t.Fatalf("code=%d", code)
	}
	var r Result
	if err := json.Unmarshal([]byte(out), &r); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	list := h.conversations(t)
	if r.Result != "今は昼です" || r.IsError || r.ToolCalls != 1 || r.StopReason != "eos" || r.Usage.PromptTokens != 20 ||
		r.Model != "fake-model" || len(list) != 1 || r.ConversationID != list[0].ID.String() {
		t.Errorf("結果: %+v", r)
	}
	code, out, _ = h.run(t, "-p", "もう一度", "--output-format", "json", "--no-save")
	json.Unmarshal([]byte(out), &r)
	if code != ExitOK || r.ConversationID != "" {
		t.Errorf("--no-save の会話の ID: %d %+v", code, r)
	}
}

// stream-json:イベントを1行ずつ(prompt は出さない)、最後に結果の行
func TestRunStreamJSON(t *testing.T) {
	h := newHarness(t, format.Output{Content: "はい"})
	code, out, _ := h.run(t, "-p", "x", "--output-format", "stream-json")
	if code != ExitOK {
		t.Fatalf("code=%d", code)
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	var types []string
	for _, l := range lines {
		var ev struct {
			Type string `json:"type"`
		}
		if err := json.Unmarshal([]byte(l), &ev); err != nil {
			t.Fatalf("%v: %s", err, l)
		}
		types = append(types, ev.Type)
	}
	if slices.Contains(types, "prompt") || !slices.Contains(types, "content") || types[len(types)-2] != "done" || types[len(types)-1] != "result" {
		t.Errorf("イベントの並び: %v", types)
	}
}

// 生成のエラーは終了コード 1 で、理由を標準エラーに1行
func TestRunGenerateError(t *testing.T) {
	h := newHarness(t, format.Output{Content: "x"})
	g := &errGen{fakeGen: h.gen}
	var out, errb bytes.Buffer
	a, _ := Parse([]string{"-p", "x", "--output-format", "json"})
	code := run(h.ctx, a, Env{Stdout: &out, Stderr: &errb, Cwd: h.cwd, Getenv: func(string) string { return "" }}, deps{gen: g, store: h.st})
	if code != ExitError || strings.Count(errb.String(), "\n") != 1 || !strings.Contains(errb.String(), "aibow-server") {
		t.Errorf("code=%d err=%q", code, errb.String())
	}
	var r Result
	if json.Unmarshal(out.Bytes(), &r); !r.IsError || r.Error == "" {
		t.Errorf("json の is_error: %s", out.String())
	}
}

type errGen struct{ *fakeGen }

func (g *errGen) Generate(context.Context, format.Prompt, engine.GenerateOptions, func(string), func(string), func(string)) (format.Output, engine.GenerateStats, error) {
	return format.Output{}, engine.GenerateStats{}, &os.PathError{Op: "dial", Path: "aibow-server", Err: os.ErrNotExist}
}

// --allowedTools に無いツールは見せない。確認の要るツールも見えないので止まらない。
// --add-dir のフォルダは読めるが、書き換えるツールを許していなければ書けない(完了の条件 4・5)
func TestRunToolsAndFolders(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "memo.txt"), []byte("メモ\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	h := newHarness(t,
		format.Output{ToolCalls: []format.ToolCall{call("read_file", "path", "memo.txt")}},
		format.Output{ToolCalls: []format.ToolCall{call("write_file", "path", "memo.txt", "content", "上書き")}},
		format.Output{Content: "読みました"})
	code, out, errs := h.run(t, "-p", "読んで", "--allowedTools", "Read", "--add-dir", dir)
	if code != ExitOK || out != "読みました\n" {
		t.Fatalf("code=%d out=%q err=%q", code, out, errs)
	}
	if got := h.gen.toolNames(0); !slices.Equal(got, []string{"read_file"}) {
		t.Errorf("見せたツール: %v", got)
	}
	_, ms, _ := h.st.Conversation(h.ctx, h.conversations(t)[0].ID)
	var results []string
	for _, m := range ms {
		if m.Role == "tool" {
			results = append(results, m.Content)
		}
	}
	if len(results) != 2 || !strings.Contains(results[0], "メモ") {
		t.Errorf("ツールの結果: %q", results)
	}
	if data, _ := os.ReadFile(filepath.Join(dir, "memo.txt")); string(data) != "メモ\n" {
		t.Errorf("許していないツールで書き換わりました: %q", data)
	}

	// 書き換えるツールを許すと、確認なしで書ける
	h2 := newHarness(t,
		format.Output{ToolCalls: []format.ToolCall{call("edit_file", "path", "memo.txt", "old_string", "メモ", "new_string", "書いた")}},
		format.Output{Content: "直しました"})
	if code, _, errs := h2.run(t, "-p", "直して", "--allowedTools", "Edit,Read", "--add-dir="+dir); code != ExitOK {
		t.Fatalf("code=%d err=%q", code, errs)
	}
	if data, _ := os.ReadFile(filepath.Join(dir, "memo.txt")); string(data) != "書いた\n" {
		t.Errorf("書けていません: %q", data)
	}
}

// echoTool は偽物の MCP のサーバーのツール。
type echoTool struct{ ran *bool }

func (echoTool) Def() tool.Def {
	return tool.Def{Name: "echo", Description: "Echo.", Parameters: []byte(`{"type": "object", "properties": {"text": {"type": "string"}}}`)}
}
func (t echoTool) Run(_ context.Context, args tool.Args) (string, error) {
	*t.ran = true
	s, _ := args["text"].(string)
	return "echo: " + s, nil
}

// --mcp-config で渡した MCP のサーバーのツールだけが見え、--allowedTools mcp__<名前> で聞かずに実行される。
// 渡さなければ MCP のサーバーのツールは見えない(完了の条件 2)
func TestRunMCPConfig(t *testing.T) {
	ran := false
	srv := httptest.NewServer(server.HTTPHandler(func(*http.Request) server.Options {
		return server.Options{Custom: []tool.Tool{echoTool{ran: &ran}}}
	}, server.HTTPOptions{}))
	defer srv.Close()
	cfg := filepath.Join(t.TempDir(), "mcp.json")
	if err := os.WriteFile(cfg, []byte(`{"mcpServers": {"memo": {"type": "http", "url": "`+srv.URL+`"}}}`), 0o644); err != nil {
		t.Fatal(err)
	}

	h := newHarness(t,
		format.Output{ToolCalls: []format.ToolCall{call("memo__echo", "text", "やあ")}},
		format.Output{Content: "返ってきました"})
	code, out, errs := h.run(t, "-p", "呼んで", "--mcp-config", cfg, "--strict-mcp-config", "--allowedTools", "mcp__memo")
	if code != ExitOK || out != "返ってきました\n" {
		t.Fatalf("code=%d out=%q err=%q", code, out, errs)
	}
	if !ran {
		t.Error("MCP のサーバーのツールが実行されていません")
	}
	if got := h.gen.toolNames(0); !slices.Equal(got, []string{"memo__echo"}) {
		t.Errorf("見せたツール: %v", got)
	}

	// --mcp-config を渡さなければ、MCP のツールは見えない(組み込みの読むだけのツールだけ)
	h2 := newHarness(t, format.Output{Content: "はい"})
	if code, _, _ := h2.run(t, "-p", "x"); code != ExitOK {
		t.Fatal(code)
	}
	if got := h2.gen.toolNames(0); slices.ContainsFunc(got, func(n string) bool { return strings.Contains(n, "__") }) ||
		!slices.Contains(got, "read_file") || slices.Contains(got, "write_file") || slices.Contains(got, "run_command") {
		t.Errorf("既定で見せたツール: %v", got)
	}
}

// --resume:前の発言に続けて答え、続けた分も残る。ほかの人の会話・見つからない ID はエラー(完了の条件 7-3)
func TestRunResume(t *testing.T) {
	h := newHarness(t, format.Output{Content: "1つ目"}, format.Output{Content: "2つ目"})
	_, out, _ := h.run(t, "-p", "はじめ", "--output-format", "json")
	var r Result
	json.Unmarshal([]byte(out), &r)

	code, out, errs := h.run(t, "-p", "つづき", "--resume", r.ConversationID, "--system-prompt", "短く答える")
	if code != ExitOK || out != "2つ目\n" {
		t.Fatalf("code=%d out=%q err=%q", code, out, errs)
	}
	msgs := h.gen.prompts[1].Messages
	var texts []string
	for _, m := range msgs {
		texts = append(texts, m.Content)
	}
	joined := strings.Join(texts, "|")
	if !strings.Contains(joined, "はじめ") || !strings.Contains(joined, "1つ目") || !strings.Contains(joined, "つづき") || !strings.Contains(joined, "短く答える") {
		t.Errorf("前の発言に続けていません: %q", texts)
	}
	id := uuid.MustParse(r.ConversationID)
	_, ms, _ := h.st.Conversation(h.ctx, id)
	if len(ms) != 4 || len(h.conversations(t)) != 1 {
		t.Errorf("続けた分が残っていません: %d 件", len(ms))
	}

	// 見つからない ID・ほかの人の会話は 1
	if code, _, errs := h.run(t, "-p", "x", "--resume", uuid.NewV7().String()); code != ExitError || !strings.Contains(errs, "見つかりません") {
		t.Errorf("見つからない ID: %d %q", code, errs)
	}
	bob := addUser(t, h.st, "bob")
	app, _, _ := aibow.LoadAppSettings(bob, h.st, initialApp)
	bcs := aibow.NewConversations(h.st, h.gen, app)
	if _, err := bcs.PrepareProfiles(bob); err != nil {
		t.Fatal(err)
	}
	other, err := bcs.Create(bob, nil)
	if err != nil {
		t.Fatal(err)
	}
	if code, _, _ := h.run(t, "-p", "x", "--resume", other.ID.String()); code != ExitError {
		t.Errorf("ほかの人の会話: %d", code)
	}
	// --no-save と一緒は 2
	if code, _, _ := h.run(t, "-p", "x", "--resume", other.ID.String(), "--no-save"); code != ExitUsage {
		t.Errorf("--no-save と一緒: %d", code)
	}
}

// --append-system-prompt は、続けるたびに同じ文を足さない
func TestAppendSystemPromptOnce(t *testing.T) {
	set := aibow.ConversationSettings{System: "既定"}
	a := Args{AppendSystemPrompt: "メモ帳から呼んでいます"}
	s1, changed, _ := overrideSettings(set, a, deps{})
	s2, changed2, _ := overrideSettings(s1, a, deps{})
	if !changed || changed2 || s2.System != "既定\n\nメモ帳から呼んでいます" {
		t.Errorf("%v %v %q", changed, changed2, s2.System)
	}
}

// 標準エラーが端末なら、待っている間の様子を段ごとに1行ずつ出す。標準出力は答えだけ
func TestRunProgress(t *testing.T) {
	h := newHarness(t,
		format.Output{Thinking: "時計を見る", ToolCalls: []format.ToolCall{call("get_current_time")}},
		format.Output{Thinking: "答える", Content: "昼です"})
	h.stderrTerminal = true
	code, out, errs := h.run(t, "-p", "今何時?", "--allowedTools", "get_current_time")
	if code != ExitOK || out != "昼です\n" {
		t.Fatalf("code=%d out=%q", code, out)
	}
	want := []string{
		"aibow-server(http://127.0.0.1:8089)に送りました。返事を待っています…",
		"考えています…",
		"ツール get_current_time を実行しています…",
		"考えています…",
		"答えを書いています…",
	}
	if got := strings.Split(strings.TrimSpace(errs), "\n"); !slices.Equal(got, want) {
		t.Errorf("様子: %q", got)
	}
}

// --continue:このフォルダで最後に残した会話を続ける。無ければ・消されていれば新しい会話。ほかのフォルダの会話は続けない
func TestRunContinue(t *testing.T) {
	h := newHarness(t, format.Output{Content: "はい"})
	count := func() int { return len(h.conversations(t)) }
	messages := func(id uuid.UUID) int {
		_, ms, _ := h.st.Conversation(h.ctx, id)
		return len(ms)
	}

	// 覚えている会話が無ければ、新しい会話で始める
	if code, _, errs := h.run(t, "-p", "はじめ", "-c"); code != ExitOK || count() != 1 {
		t.Fatalf("code=%d err=%q 会話 %d", code, errs, count())
	}
	first := h.conversations(t)[0].ID
	// --continue なしで残した会話も、次の --continue で続く(Claude Code と同じ)
	if code, _, _ := h.run(t, "-p", "つづき", "--continue"); code != ExitOK || count() != 1 || messages(first) != 4 {
		t.Fatalf("続けていません: code=%d 会話 %d 発言 %d", code, count(), messages(first))
	}
	// ほかのフォルダでは、そのフォルダの会話(無ければ新しい会話)
	h.cwd = t.TempDir()
	if code, _, _ := h.run(t, "-p", "べつ", "-c"); code != ExitOK || count() != 2 || messages(first) != 4 {
		t.Fatalf("ほかのフォルダ: code=%d 会話 %d", code, count())
	}
	second := h.conversations(t)[0].ID
	// 消された会話は、新しい会話で始める
	if err := h.st.DeleteConversation(h.ctx, second); err != nil {
		t.Fatal(err)
	}
	if code, _, _ := h.run(t, "-p", "また", "-c"); code != ExitOK || count() != 2 {
		t.Fatalf("消された会話: code=%d 会話 %d", code, count())
	}
	// --no-save・--resume とは一緒に使えない
	for _, argv := range [][]string{{"-p", "x", "-c", "--no-save"}, {"-p", "x", "-c", "--resume", first.String()}} {
		if code, _, _ := h.run(t, argv...); code != ExitUsage {
			t.Errorf("%v: %d", argv, code)
		}
	}
}

// aibow-cli で作った会話には印が付く(0074)。続けても印はそのまま
func TestRunOrigin(t *testing.T) {
	h := newHarness(t, format.Output{Content: "はい"})
	if code, _, errs := h.run(t, "-p", "はじめ", "-c"); code != ExitOK {
		t.Fatalf("code=%d err=%q", code, errs)
	}
	if code, _, errs := h.run(t, "-p", "つづき", "-c"); code != ExitOK {
		t.Fatalf("code=%d err=%q", code, errs)
	}
	list := h.conversations(t)
	if len(list) != 1 || list[0].Origin != aibow.OriginCLI {
		t.Errorf("会話 = %+v", list)
	}
}
