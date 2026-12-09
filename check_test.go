package aibow

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/secondarykey/aibow/format"
	"github.com/secondarykey/aibow/tool"
)

// checkRun は、偽の確認の1回分の結果(本物の go は呼ばない)。
type checkRun struct {
	out  string
	code int
	err  error
}

// fakeCheck は、確認のコマンドを偽物にする。runs を呼ばれた順に返し(足りなければ最後のものを繰り返す)、呼ばれたフォルダを覚える。
// 実行中の出力(0077)が流れることも確かめられるよう、出力の書き先にも渡す
func fakeCheck(t *testing.T, runs ...checkRun) *[]string {
	t.Helper()
	var dirs []string
	old := checkShell
	oldLook := lookGo
	checkShell = func(ctx context.Context, dir, command string) (string, int, error) {
		dirs = append(dirs, dir)
		if command != checkCommand {
			t.Errorf("確認のコマンド = %q", command)
		}
		r := runs[min(len(dirs), len(runs))-1]
		if w := tool.OutputOf(ctx); w != nil {
			w("live: " + r.out)
		}
		return r.out, r.code, r.err
	}
	lookGo = func() error { return nil }
	t.Cleanup(func() { checkShell, lookGo = old, oldLook })
	return &dirs
}

var (
	checkFail = checkRun{out: "--- FAIL: TestAdd\nFAIL", code: 1}
	checkPass = checkRun{out: "ok  \texample/proj\t0.1s", code: 0}
)

// newCheckConversation は、worktree の会話で、メインのフォルダの直下に go.mod があるもの(確認が回る会話)。
func newCheckConversation(t *testing.T, g *fakeGen) (*Conversations, Conversation, string) {
	t.Helper()
	cs, c, repo := newWorktreeConversation(t, g)
	if err := os.WriteFile(filepath.Join(repo, "go.mod"), []byte("module example/proj\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitIn(t, repo, "add", "-A")
	gitIn(t, repo, "commit", "-q", "-m", "go.mod")
	return cs, c, repo
}

// checksOf は、会話に保存された確認の発言。
func checksOf(t *testing.T, cs *Conversations, c Conversation) []StoredMessage {
	t.Helper()
	_, ms, err := cs.Get(ctx, c.ID)
	if err != nil {
		t.Fatal(err)
	}
	var out []StoredMessage
	for _, m := range ms {
		if m.Check != nil {
			out = append(out, m)
		}
	}
	return out
}

func eventCount(evs []ChatEvent, typ string) int {
	n := 0
	for _, ev := range evs {
		if ev.Type == typ {
			n++
		}
	}
	return n
}

var writeCall = toolCall("write_file", "path", "a.go", "content", "package main\n")

// 書き換えた送信では、答えたあとに確認が回り、落ちたら結果を渡して直させ、通ったら「通った」の確認で終わる(完了の条件 1・4・6)
func TestCheckFixesAfterFailure(t *testing.T) {
	g := &fakeGen{replies: []fakeReply{
		{content: "Add func"}, // worktree の名前
		{toolCalls: []format.ToolCall{writeCall}},
		{content: "書きました"},
		{toolCalls: []format.ToolCall{toolCall("edit_file", "path", "a.go", "old_string", "package main", "new_string", "package main // fixed")}},
		{content: "直しました"},
	}}
	cs, c, _ := newCheckConversation(t, g)
	dirs := fakeCheck(t, checkFail, checkPass)

	evs := send(t, cs, c, "足して")
	if errs := errorsOf(evs); len(errs) != 0 {
		t.Fatalf("エラー: %v", errs)
	}
	wt, _, _ := cs.workspaces.Worktree(c.ID.String())
	if len(*dirs) != 2 || (*dirs)[0] != wt.Path {
		t.Fatalf("確認を動かしたフォルダ = %v(worktree %s で2回のはず)", *dirs, wt.Path)
	}
	checks := checksOf(t, cs, c)
	if len(checks) != 2 {
		t.Fatalf("確認の発言 %d 件", len(checks))
	}
	failed, passed := checks[0], checks[1]
	if failed.Role != "user" || !failed.Check.Failed() || failed.Check.Round != 1 || failed.Check.Code != 1 || failed.Check.Stopped {
		t.Errorf("落ちた確認 = %+v", failed.Check)
	}
	want := "The check `go build ./... && go test ./...` failed (exit code 1). Fix the code so that the check passes. Do not edit tests to make them pass.\n\n--- FAIL: TestAdd\nFAIL"
	if failed.Content != want {
		t.Errorf("モデルに渡す文:\n%s", failed.Content)
	}
	if !passed.Check.Passed || passed.Check.Round != 2 || passed.Content != checkPass.out {
		t.Errorf("通った確認 = %+v %q", passed.Check, passed.Content)
	}
	// 直しの回の生成には、落ちた結果が user の発言として渡る(ツールの結果ではない)
	fix := g.calls[3].messages
	if last := fix[len(fix)-1]; last.Role != "user" || last.Content != want {
		t.Errorf("直しの回の最後の発言 = %+v", last)
	}
	if eventCount(evs, "check_start") != 2 || eventCount(evs, "check_result") != 2 {
		t.Errorf("確認のイベント: start %d・result %d", eventCount(evs, "check_start"), eventCount(evs, "check_result"))
	}
	var live []string
	for _, ev := range evs {
		if ev.Type == "tool_output" && strings.HasPrefix(ev.Text, "live: ") {
			live = append(live, ev.Text)
		}
	}
	if len(live) != 2 {
		t.Errorf("確認の実行中の出力 = %v", live)
	}

	// 通った確認はモデルに渡さず、落ちた確認は渡す(決定事項 J)
	_, ms, _ := cs.Get(ctx, c.ID)
	model := forModel(ms)
	if containsID(model, passed) || !containsID(model, failed) {
		t.Error("モデルに渡す履歴の確認の発言が違います")
	}
}

func containsID(ms []StoredMessage, m StoredMessage) bool {
	for _, x := range ms {
		if x.ID == m.ID {
			return true
		}
	}
	return false
}

// 直しは2回まで。3回目も落ちたら落ちた結果を残して止め、次の送信ではその結果がモデルに渡る。次の送信ではまた1回目から数える(決定事項 4・D・K)
func TestCheckStopsAfterTwoFixes(t *testing.T) {
	var replies []fakeReply
	replies = append(replies, fakeReply{content: "Add func"})
	for range 3 {
		replies = append(replies, fakeReply{toolCalls: []format.ToolCall{writeCall}}, fakeReply{content: "直しました"})
	}
	replies = append(replies, fakeReply{content: "見ました"}) // 次の送信(書き換えない)
	g := &fakeGen{replies: replies}
	cs, c, _ := newCheckConversation(t, g)
	dirs := fakeCheck(t, checkFail)

	evs := send(t, cs, c, "足して")
	if errs := errorsOf(evs); len(errs) != 0 {
		t.Fatalf("エラー: %v", errs)
	}
	checks := checksOf(t, cs, c)
	if len(*dirs) != maxChecks || len(checks) != maxChecks {
		t.Fatalf("確認 %d 回・発言 %d 件(%d 回のはず)", len(*dirs), len(checks), maxChecks)
	}
	for i, m := range checks {
		if m.Check.Round != i+1 || m.Check.Stopped != (i == maxChecks-1) {
			t.Errorf("確認 %d = %+v", i+1, m.Check)
		}
	}
	if n := len(g.calls); n != 7 {
		t.Errorf("生成 %d 回(名前 1 + 3 周 × 2 のはず)", n)
	}

	// 次の送信では、落ちたまま止めた確認がモデルに渡る
	send(t, cs, c, "続けて")
	if p := g.calls[len(g.calls)-1].prompt; !strings.Contains(p, checks[2].Content) {
		t.Errorf("落ちたまま止めた確認がモデルに渡っていません:\n%s", p)
	}
	if len(*dirs) != maxChecks {
		t.Error("書き換えなかった送信で確認が回りました")
	}

	// 書き換えた送信では、また1回目から回る
	g.replies = []fakeReply{{toolCalls: []format.ToolCall{writeCall}}, {content: "直しました"}}
	fakeCheck(t, checkPass)
	send(t, cs, c, "もう一度")
	checks = checksOf(t, cs, c)
	if last := checks[len(checks)-1]; !last.Check.Passed || last.Check.Round != 1 {
		t.Errorf("次の送信の確認 = %+v", last.Check)
	}
}

// 確認が回らないとき:質問だけ・書き換えなかった送信・go.mod の無いリポジトリ・worktree でない会話(完了の条件 3)
func TestCheckNotRun(t *testing.T) {
	t.Run("書き換えない", func(t *testing.T) {
		g := &fakeGen{replies: []fakeReply{
			{content: "Read"},
			{toolCalls: []format.ToolCall{toolCall("read_file", "path", "main.go")}},
			{content: "読みました"},
		}}
		cs, c, _ := newCheckConversation(t, g)
		dirs := fakeCheck(t, checkFail)
		send(t, cs, c, "読んで")
		if len(*dirs) != 0 || len(checksOf(t, cs, c)) != 0 {
			t.Error("確認が回りました")
		}
	})
	t.Run("go.mod が無い", func(t *testing.T) {
		g := &fakeGen{replies: []fakeReply{{content: "Add"}, {toolCalls: []format.ToolCall{writeCall}}, {content: "書きました"}}}
		cs, c, _ := newWorktreeConversation(t, g)
		dirs := fakeCheck(t, checkFail)
		send(t, cs, c, "足して")
		if len(*dirs) != 0 {
			t.Error("確認が回りました")
		}
	})
	t.Run("worktree でない", func(t *testing.T) {
		// 切り替えを入れていなくても、作れる会話では最初の送信で worktree の名前を書かせる(worktreename.go)
		g := &fakeGen{replies: []fakeReply{{content: "Add"}, {toolCalls: []format.ToolCall{writeCall}}, {content: "書きました"}}}
		cs, c, repo := newCheckConversation(t, g)
		c.Settings.Worktree = false
		if err := cs.UpdateSettings(ctx, c.ID, c.Settings); err != nil {
			t.Fatal(err)
		}
		dirs := fakeCheck(t, checkFail)
		sendAnswering(cs, ctx, c, "足して", func(r *ConfirmRequest) bool { return cs.Confirm(ctx, c.ID, r.ID, true, "") == nil })
		if fileText(t, repo, "a.go") != "package main\n" {
			t.Fatal("書き換えが本体に入っていません(テストの準備の間違い)")
		}
		if len(*dirs) != 0 {
			t.Error("worktree でない会話で確認が回りました")
		}
	})
	t.Run("書き込みを拒否した", func(t *testing.T) {
		g := &fakeGen{replies: []fakeReply{{content: "Add"}, {toolCalls: []format.ToolCall{toolCall("write_file", "path", "a.go", "content", "x", "folder", "other")}}, {content: "書けませんでした"}}}
		cs, c, _ := newCheckConversation(t, g)
		dirs := fakeCheck(t, checkFail)
		send(t, cs, c, "足して")
		if len(*dirs) != 0 {
			t.Error("書き込めなかった送信で確認が回りました")
		}
	})
}

// 直しの回で何も書き換えなかったら、もう確かめずに止める(決定事項 C)
func TestCheckStopsWhenFixWritesNothing(t *testing.T) {
	g := &fakeGen{replies: []fakeReply{
		{content: "Add"},
		{toolCalls: []format.ToolCall{writeCall}},
		{content: "書きました"},
		{content: "もう書いてあります"},
	}}
	cs, c, _ := newCheckConversation(t, g)
	dirs := fakeCheck(t, checkFail)
	evs := send(t, cs, c, "足して")
	if len(*dirs) != 1 || len(checksOf(t, cs, c)) != 1 {
		t.Fatalf("確認 %d 回", len(*dirs))
	}
	if eventCount(evs, "notice") != 1 {
		t.Error("確認をやめたお知らせがありません")
	}
	if len(g.calls) != 4 {
		t.Errorf("生成 %d 回", len(g.calls))
	}
}

// go が見つからないときは確かめずに止め、その発言はモデルに渡さない(決定事項 G)
func TestCheckWithoutGo(t *testing.T) {
	g := &fakeGen{replies: []fakeReply{{content: "Add"}, {toolCalls: []format.ToolCall{writeCall}}, {content: "書きました"}}}
	cs, c, _ := newCheckConversation(t, g)
	dirs := fakeCheck(t, checkFail)
	lookGo = func() error { return errors.New("not found") }
	send(t, cs, c, "足して")
	checks := checksOf(t, cs, c)
	if len(*dirs) != 0 || len(checks) != 1 || !checks[0].Check.Skipped || checks[0].Check.Failed() {
		t.Fatalf("確認 %d 回・発言 %+v", len(*dirs), checks)
	}
	if len(g.calls) != 3 {
		t.Errorf("直しの回を生成しました(生成 %d 回)", len(g.calls))
	}
	_, ms, _ := cs.Get(ctx, c.ID)
	if containsID(forModel(ms), checks[0]) {
		t.Error("確かめていない確認がモデルに渡ります")
	}
}

// 時間切れは落ちた扱いで、モデルにはそう書いて渡す(決定事項 G)
func TestCheckTimeout(t *testing.T) {
	g := &fakeGen{replies: []fakeReply{{content: "Add"}, {toolCalls: []format.ToolCall{writeCall}}, {content: "書きました"}, {content: "見ました"}}}
	cs, c, _ := newCheckConversation(t, g)
	fakeCheck(t, checkRun{out: "=== RUN TestSlow", err: context.DeadlineExceeded})
	send(t, cs, c, "足して")
	checks := checksOf(t, cs, c)
	if len(checks) != 1 || !checks[0].Check.Timeout || !checks[0].Check.Failed() || checks[0].Check.Code != -1 {
		t.Fatalf("確認 = %+v", checks)
	}
	if !strings.Contains(checks[0].Content, "failed (it did not finish within 120 seconds)") || !strings.HasSuffix(checks[0].Content, "=== RUN TestSlow") {
		t.Errorf("モデルに渡す文:\n%s", checks[0].Content)
	}
}

// 止められた・ツールの上限で止まった・ツールを見せずに答えさせた回で終わったときは確かめない。ツールの 20 回は直しの回ごとに数え直す(完了の条件 5)
func TestCheckSkippedWhenStopped(t *testing.T) {
	t.Run("ツールの上限", func(t *testing.T) {
		replies := []fakeReply{{content: "Add"}}
		for range maxToolCalls + 1 {
			replies = append(replies, fakeReply{toolCalls: []format.ToolCall{writeCall, toolCall("read_file", "path", "main.go")}})
		}
		g := &fakeGen{replies: replies}
		cs, c, _ := newCheckConversation(t, g)
		dirs := fakeCheck(t, checkFail)
		var evs []ChatEvent
		cs.Send(ctx, c.ID, "足して", nil, func(ev ChatEvent) { evs = append(evs, ev) })
		if len(errorsOf(evs)) != 1 || len(*dirs) != 0 {
			t.Errorf("エラー %q・確認 %d 回", errorsOf(evs), len(*dirs))
		}
	})
	t.Run("ツールを見せずに答えさせた", func(t *testing.T) {
		g := &fakeGen{replies: []fakeReply{
			{content: "Add"},
			{toolCalls: []format.ToolCall{writeCall}},
			{toolCalls: []format.ToolCall{writeCall}}, // 同じ呼び出しが続いた → 次はツールを見せずに答えさせる(0028)
			{content: "書きました"},
		}}
		cs, c, _ := newCheckConversation(t, g)
		dirs := fakeCheck(t, checkFail)
		send(t, cs, c, "足して")
		if len(*dirs) != 0 {
			t.Error("ツールを見せずに答えさせた回のあとで確認が回りました")
		}
	})
	t.Run("確認の途中で停止", func(t *testing.T) {
		g := &fakeGen{replies: []fakeReply{{content: "Add"}, {toolCalls: []format.ToolCall{writeCall}}, {content: "書きました"}}}
		cs, c, _ := newCheckConversation(t, g)
		cctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		fakeCheck(t, checkFail)
		inner := checkShell
		checkShell = func(ctx context.Context, dir, command string) (string, int, error) {
			cancel()
			inner(ctx, dir, command)
			return "", 0, context.Canceled
		}
		var evs []ChatEvent
		cs.Send(cctx, c.ID, "足して", nil, func(ev ChatEvent) { evs = append(evs, ev) })
		if len(checksOf(t, cs, c)) != 0 || len(errorsOf(evs)) != 0 {
			t.Errorf("確認の発言 %d 件・エラー %v", len(checksOf(t, cs, c)), errorsOf(evs))
		}
	})
	t.Run("直しの回ごとに数え直す", func(t *testing.T) {
		replies := []fakeReply{{content: "Add"}}
		for range maxToolCalls {
			replies = append(replies, fakeReply{toolCalls: []format.ToolCall{writeCall}})
		}
		replies = append(replies, fakeReply{content: "書きました"})
		for range maxToolCalls {
			replies = append(replies, fakeReply{toolCalls: []format.ToolCall{toolCall("write_file", "path", "b.go", "content", "package main\n")}})
		}
		replies = append(replies, fakeReply{content: "直しました"})
		g := &fakeGen{replies: replies}
		cs, c, _ := newCheckConversation(t, g)
		// 同じ呼び出しが続くとツールを見せずに答えさせるので、毎回違う呼び出しにする
		for i := range replies {
			if len(replies[i].toolCalls) == 1 {
				replies[i].toolCalls = []format.ToolCall{toolCall("write_file", "path", "f"+string(rune('a'+i%26))+".go", "content", strings.Repeat("x", i))}
			}
		}
		dirs := fakeCheck(t, checkFail, checkPass)
		evs := send(t, cs, c, "足して")
		if errs := errorsOf(evs); len(errs) != 0 {
			t.Fatalf("エラー: %v", errs)
		}
		if len(*dirs) != 2 {
			t.Errorf("確認 %d 回", len(*dirs))
		}
	})
}

// 作り直すは、確認と直しの回も含めた送信まるごとを作り直す(決定事項 R)
func TestCheckRegenerateWholeTurn(t *testing.T) {
	g := &fakeGen{replies: []fakeReply{
		{content: "Add"},
		{toolCalls: []format.ToolCall{writeCall}},
		{content: "書きました"},
		{toolCalls: []format.ToolCall{writeCall}},
		{content: "直しました"},
		{content: "作り直しました"},
	}}
	cs, c, _ := newCheckConversation(t, g)
	fakeCheck(t, checkFail, checkPass)
	send(t, cs, c, "足して")
	if len(checksOf(t, cs, c)) != 2 {
		t.Fatal("確認が2回回っていません")
	}
	var evs []ChatEvent
	cs.Regenerate(ctx, c.ID, func(ev ChatEvent) { evs = append(evs, ev) })
	if errs := errorsOf(evs); len(errs) != 0 {
		t.Fatalf("エラー: %v", errs)
	}
	_, ms, _ := cs.Get(ctx, c.ID)
	if len(ms) != 2 || ms[0].Content != "足して" || ms[1].Content != "作り直しました" {
		for _, m := range ms {
			t.Logf("%s: %q", m.Role, m.Content)
		}
		t.Error("送信まるごとが作り直されていません")
	}
}
