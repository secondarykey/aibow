package aibow

import (
	"context"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/secondarykey/aibow/config"
	"github.com/secondarykey/aibow/format"
	"github.com/secondarykey/aibow/mcp/client"
	"github.com/secondarykey/aibow/tool"
)

func runCommandCall(command string) format.ToolCall {
	return toolCall("run_command", "command", command)
}

// カードで git status を「この会話の間」実行すると、git status -s は聞かれず、git push は聞かれる(完了の条件 3)。
// 覚えるのは頭だけで、run_command 全部ではない。カードに効く先(まだ許していない頭)が付く
func TestCommandHeadsForConversation(t *testing.T) {
	g := &fakeGen{replies: []fakeReply{
		{toolCalls: []format.ToolCall{runCommandCall("git status")}},
		{toolCalls: []format.ToolCall{runCommandCall("git status -s")}},
		{toolCalls: []format.ToolCall{runCommandCall("git status && git push")}},
		{content: "終わりました"},
	}}
	cs, c, _ := newWorkDirConversation(t, g)
	var reqs []*ConfirmRequest
	evs := sendAnswering(cs, context.Background(), c, "状態を見て", func(r *ConfirmRequest) bool {
		reqs = append(reqs, r)
		if len(reqs) == 1 {
			return cs.Answer(ctx, c.ID, r.ID, Confirmation{Approved: true, Remember: config.ToolAllow}) == nil
		}
		return cs.Answer(ctx, c.ID, r.ID, Confirmation{Approved: false}) == nil
	})
	if errs := errorsOf(evs); len(errs) != 0 {
		t.Fatalf("エラー: %v", errs)
	}
	if len(reqs) != 2 {
		t.Fatalf("聞いたのは git status と git push の2回のはず: %d 回", len(reqs))
	}
	if !reqs[0].ByHead || !slices.Equal(reqs[0].Heads, []string{"git status"}) {
		t.Errorf("1回目のカード: %+v", reqs[0])
	}
	if !reqs[1].ByHead || !slices.Equal(reqs[1].Heads, []string{"git push"}) {
		t.Errorf("2回目のカードは、まだ許していない頭だけ: %+v", reqs[1])
	}
	conv, _, _ := cs.Get(ctx, c.ID)
	if !maps.Equal(conv.Settings.CommandRules, map[string]config.ToolPolicy{"git status *": config.ToolAllow}) {
		t.Errorf("会話のコマンドの許可: %v", conv.Settings.CommandRules)
	}
	if _, ok := conv.Settings.ToolPolicies["run_command"]; ok {
		t.Errorf("run_command 全体の扱いを変えてしまった: %v", conv.Settings.ToolPolicies)
	}
	rs := toolResults(t, cs, c)
	if len(rs) != 3 {
		t.Fatalf("結果: %d 件", len(rs))
	}
	if d := rs[0].ToolResult.Confirm; d == nil || !slices.Equal(d.Heads, []string{"git status"}) {
		t.Errorf("1回目の答えに頭が残っていない: %+v", d)
	}
	if rs[1].ToolResult.Confirm != nil || !strings.Contains(rs[1].ToolResult.AllowedBy, "git status はこの会話で許しています") {
		t.Errorf("2回目は聞かずに、理由を残す: %+v", rs[1].ToolResult)
	}
}

// 「この返事の間」の拒否は、その頭のコマンドを聞かずに断る(どのコマンドかが分かる文で)。次の送信ではまた聞く
func TestCommandHeadsOffForReply(t *testing.T) {
	g := &fakeGen{replies: []fakeReply{
		{toolCalls: []format.ToolCall{runCommandCall("git push")}},
		{toolCalls: []format.ToolCall{runCommandCall("git push origin main")}},
		{content: "やめました"},
		{toolCalls: []format.ToolCall{runCommandCall("git push")}},
		{content: "やめました"},
	}}
	cs, c, _ := newWorkDirConversation(t, g)
	asked := 0
	sendAnswering(cs, context.Background(), c, "push して", func(r *ConfirmRequest) bool {
		asked++
		return cs.Answer(ctx, c.ID, r.ID, Confirmation{Approved: false, Remember: config.ToolOff, ForReply: true}) == nil
	})
	rs := toolResults(t, cs, c)
	if asked != 1 || len(rs) != 2 {
		t.Fatalf("聞いた %d 回・結果 %d 件", asked, len(rs))
	}
	if !strings.Contains(rs[1].Content, "git push で始まるコマンドを使わない") || rs[1].ToolResult.Confirm == nil || !rs[1].ToolResult.Confirm.ForReply {
		t.Errorf("聞かずに断る: %+v", rs[1])
	}
	conv, _, _ := cs.Get(ctx, c.ID)
	if len(conv.Settings.CommandRules) != 0 {
		t.Errorf("この返事の間は会話の設定に書かない: %v", conv.Settings.CommandRules)
	}
	sendAnswering(cs, context.Background(), c, "もう一度", func(r *ConfirmRequest) bool {
		asked++
		return cs.Answer(ctx, c.ID, r.ID, Confirmation{Approved: false}) == nil
	})
	if asked != 2 {
		t.Errorf("次の送信ではまた聞く: %d 回", asked)
	}
}

// 「この会話の間」の拒否は、その頭を会話で「使わない」にする(run_command はモデルに見せたまま)
func TestCommandHeadsOffForConversation(t *testing.T) {
	cs, c, _ := newWorkDirConversation(t, &fakeGen{})
	if err := cs.SetCommandRules(ctx, c.ID, []string{"git push"}, config.ToolOff); err != nil {
		t.Fatal(err)
	}
	conv, _, _ := cs.Get(ctx, c.ID)
	rc := tool.Find(cs.toolsFor(conv.Settings), "run_command")
	if rc == nil {
		t.Fatal("run_command が見えなくなった")
	}
	got := cs.callPolicyOf(ctx, c.ID, conv.Settings, rc, tool.Args{"command": "go vet ./... && git push -f"})
	if got.policy != config.ToolOff || !strings.Contains(got.why, "git push") || got.confirm == nil || got.confirm.ForReply {
		t.Errorf("頭ごとの off: %+v", got)
	}
}

// worktree の会話では go build・go vet・go test を聞かずに通す。つないだコマンドの決まりも同じ(完了の条件 4)
func TestWorktreeCommands(t *testing.T) {
	cs, c, _ := newWorktreeConversation(t, &fakeGen{})
	conv, _, _ := cs.Get(ctx, c.ID)
	rc := tool.Find(cs.toolsFor(conv.Settings), "run_command")
	cases := []struct {
		command string
		folder  string
		want    config.ToolPolicy
		heads   []string
	}{
		{"go test ./...", "", config.ToolAllow, nil},
		{"go build ./... && go vet ./...", "", config.ToolAllow, nil},
		{"go test ./... > out.txt", "", config.ToolAsk, nil},
		{"go test ./... && rm x", "", config.ToolAsk, []string{"rm x"}},
		{"go test ./...", "other", config.ToolAsk, []string{"go test"}}, // worktree でないフォルダ
	}
	for _, k := range cases {
		args := tool.Args{"command": k.command}
		if k.folder != "" {
			args["folder"] = k.folder
		}
		got := cs.callPolicyOf(ctx, c.ID, conv.Settings, rc, args)
		if got.policy != k.want || !slices.Equal(got.heads, k.heads) {
			t.Errorf("%q(folder %q): %+v、want %s %v", k.command, k.folder, got, k.want, k.heads)
		}
		if got.policy == config.ToolAllow && !strings.Contains(got.why, "worktree では") {
			t.Errorf("%q: 理由 %q", k.command, got.why)
		}
	}
	// 本体を直接扱う会話では聞く
	conv.Settings.Worktree = false
	if got := cs.callPolicyOf(ctx, c.ID, conv.Settings, rc, tool.Args{"command": "go test ./..."}); got.policy != config.ToolAsk {
		t.Errorf("本体の会話の go test = %s", got.policy)
	}
}

// PC の既定で「確認する」にしても、worktree の中への書き込みは聞かない(決定事項 2)。aibow の中の MCP 越し(askFor)でも同じ
func TestWorktreeWritesWithPCAsk(t *testing.T) {
	g := &fakeGen{replies: []fakeReply{
		{content: "add-file"}, // 最初の送信では、先に worktree の名前を書かせる
		{toolCalls: []format.ToolCall{toolCall("write_file", "path", "a.txt", "content", "hi")}},
		{toolCalls: []format.ToolCall{runCommandCall("go vet ./...")}},
		{content: "書きました"},
	}}
	cs, c, _ := newWorktreeConversation(t, g)
	l := client.NewLocal(client.Options{Version: "test"})
	t.Cleanup(l.Close)
	cs.SetLocalTools(l)
	prefs := &config.ToolPrefs{}
	prefs.SetToolPolicy("write_file", config.ToolAsk)
	cs.SetToolPrefs(prefs)
	asked := 0
	sendAnswering(cs, context.Background(), c, "書いて", func(r *ConfirmRequest) bool {
		asked++
		return cs.Answer(ctx, c.ID, r.ID, Confirmation{Approved: false}) == nil
	})
	if asked != 0 {
		t.Errorf("worktree の中への書き込みと go vet は聞かない: %d 回聞いた", asked)
	}
	rs := toolResults(t, cs, c)
	if len(rs) != 2 || !strings.Contains(rs[0].ToolResult.AllowedBy, "worktree の中") || !strings.Contains(rs[1].ToolResult.AllowedBy, "go vet") {
		for _, r := range rs {
			t.Logf("%s: %q", r.ToolResult.Call.Name, r.ToolResult.AllowedBy)
		}
		t.Errorf("理由が残っていない")
	}
}

// aibow-cli の Bash(go test *):go test だけを通し、ほかのコマンドは聞かずに断る(完了の条件 6)
func TestFixedCommands(t *testing.T) {
	cs, c, _ := newWorkDirConversation(t, &fakeGen{})
	cs.SetFixedTools(&FixedTools{
		Policy: func(group, name string, confirmable bool) config.ToolPolicy {
			if name == "run_command" {
				return config.ToolAsk
			}
			return config.ToolOff
		},
		Commands: []string{"go test *"},
	})
	conv, _, _ := cs.Get(ctx, c.ID)
	rc := tool.RunCommand(".")
	if got := cs.callPolicyOf(ctx, c.ID, conv.Settings, rc, tool.Args{"command": "go test ./..."}); got.policy != config.ToolAllow {
		t.Errorf("go test: %+v", got)
	}
	for _, cmd := range []string{"rm x", "go test ./... > out.txt", "go test ./... && go vet ./..."} {
		got := cs.callPolicyOf(ctx, c.ID, conv.Settings, rc, tool.Args{"command": cmd})
		if got.policy != config.ToolOff || !strings.HasPrefix(got.why, errorPrefix) {
			t.Errorf("%q は断る: %+v", cmd, got)
		}
	}
}

// 会話の設定の画面からは、コマンドの許可を消せるが足せない(決定事項 5・9)
func TestCommandRulesFromScreen(t *testing.T) {
	cs, c, _ := newWorkDirConversation(t, &fakeGen{})
	if err := cs.SetCommandRules(ctx, c.ID, []string{"git status", "go test"}, config.ToolAllow); err != nil {
		t.Fatal(err)
	}
	conv, _, _ := cs.Get(ctx, c.ID)
	s := conv.Settings
	s.CommandRules = map[string]config.ToolPolicy{"git status *": config.ToolAllow, "rm *": config.ToolAllow}
	if err := cs.UpdateSettings(ctx, c.ID, s); err != nil {
		t.Fatal(err)
	}
	conv, _, _ = cs.Get(ctx, c.ID)
	if !maps.Equal(conv.Settings.CommandRules, map[string]config.ToolPolicy{"git status *": config.ToolAllow}) {
		t.Errorf("画面から: %v", conv.Settings.CommandRules)
	}
	if got := SettingsChanges(s, conv.Settings); !slices.Equal(got, []string{"ツール"}) {
		t.Errorf("変えた項目: %v", got)
	}
}
