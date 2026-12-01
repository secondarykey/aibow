package aibow

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/secondarykey/aibow/config"
	"github.com/secondarykey/aibow/format"
	"github.com/secondarykey/aibow/tool"
)

// allowOnly は、names のツールだけを確認せずに使う決まり(aibow-cli の --allowedTools と同じ形)。
func allowOnly(names ...string) func(group, name string, confirmable bool) config.ToolPolicy {
	return func(group, name string, _ bool) config.ToolPolicy {
		if slices.Contains(names, name) || (group != "" && slices.Contains(names, group)) {
			return config.ToolAllow
		}
		return config.ToolOff
	}
}

// その回だけの決まり(0071 の決定事項 19):会話で選んでいない MCP のサーバーも使い、許したツールだけを見せ、確認せずに実行する。
// 会話の設定には何も書かない。
func TestFixedTools(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "memo.txt"), []byte("メモ\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	g := &fakeGen{replies: []fakeReply{
		{toolCalls: []format.ToolCall{toolCall("remote_list", "paths", `["a"]`)}},
		{toolCalls: []format.ToolCall{toolCall("edit_file", "path", "memo.txt", "old_string", "メモ", "new_string", "書いた")}}, // 見せていないツール
		{toolCalls: []format.ToolCall{toolCall("read_file", "path", "memo.txt")}},
		{content: "読みました"},
	}}
	cs, _, c := newToolConversation(t, g)
	rt := &remoteTool{name: "remote_list"}
	cs.SetRemoteTools(&fakeRemote{tools: []tool.Tool{rt}})
	cs.SetFixedTools(&FixedTools{
		Folders: []tool.Folder{{Name: "work", Path: dir, Main: true}},
		Servers: []string{"fake"},
		Policy:  allowOnly("read_file", "fake"),
	})

	evs := sendAnswering(cs, ctx, c, "読んで", func(*ConfirmRequest) bool {
		t.Error("許したツールで確認を待ちました")
		return false
	})
	if errs := errorsOf(evs); len(errs) != 0 {
		t.Fatalf("エラー: %v", errs)
	}
	if !rt.ran {
		t.Error("許した MCP のサーバーのツールが実行されていません")
	}
	if got := promptToolNames(g.calls[0]); !slices.Equal(got, []string{"read_file", "remote_list"}) {
		t.Errorf("モデルに見せたツール: %v", got)
	}
	if data, _ := os.ReadFile(filepath.Join(dir, "memo.txt")); string(data) != "メモ\n" {
		t.Errorf("見せていないツールで書き換わりました: %q", data)
	}
	_, ms, _ := cs.Get(ctx, c.ID)
	if last := ms[len(ms)-1]; last.Content != "読みました" {
		t.Errorf("最後の返事: %q", last.Content)
	}
	got, _, _ := cs.Get(ctx, c.ID)
	if len(got.Settings.MCPServers) != 0 || got.Settings.Workspace != "" || len(got.Settings.ToolPolicies) != 0 {
		t.Errorf("会話の設定に書きました: %+v", got.Settings)
	}
}

// プロファイルで使えないツール・グループは、その回だけの決まりで許しても使えない
func TestFixedToolsKeepProfileRules(t *testing.T) {
	g := &fakeGen{content: "はい"}
	cs, _, c := newToolConversation(t, g)
	cs.SetRemoteTools(&fakeRemote{tools: []tool.Tool{&remoteTool{name: "remote_list"}}, started: true})
	cs.SetFixedTools(&FixedTools{Servers: []string{"fake"}, Policy: allowOnly("get_current_time", "calculate", "fake")})
	set := c.Settings
	set.profile = &Profile{Rules: ProfileRules{Off: ProfileOff{Tools: []string{"calculate"}, Servers: []string{"fake"}}}}
	var names []string
	for _, t := range cs.toolsFor(set) {
		names = append(names, t.Def().Name)
	}
	if !slices.Equal(names, []string{"get_current_time"}) {
		t.Errorf("使えるツール: %v", names)
	}
}
