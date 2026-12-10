package cli

import (
	"slices"
	"testing"
)

// claude -p の呼び方をそのまま読める(0071 の決定事項 2・6〜9)
func TestParseClaudeStyle(t *testing.T) {
	a, err := Parse([]string{"-p", "メモを直して", "--mcp-config", "m.json", "--strict-mcp-config",
		"--allowedTools", "mcp__binder,Read,Grep,Glob", "--add-dir=D:/notes"})
	if err != nil {
		t.Fatal(err)
	}
	if a.Prompt != "メモを直して" || a.PromptStdin {
		t.Errorf("依頼の文: %q stdin=%v", a.Prompt, a.PromptStdin)
	}
	if !slices.Equal(a.MCPConfigs, []string{"m.json"}) || !slices.Equal(a.AddDirs, []string{"D:/notes"}) {
		t.Errorf("mcp-config %v / add-dir %v", a.MCPConfigs, a.AddDirs)
	}
	if !a.AllowedSet || !slices.Equal(a.AllowedTools, []string{"mcp__binder", "Read", "Grep", "Glob"}) {
		t.Errorf("allowedTools: %v", a.AllowedTools)
	}
	if a.OutputFormat != FormatText {
		t.Errorf("既定の出力の形: %q", a.OutputFormat)
	}
}

func TestParsePrompt(t *testing.T) {
	for _, c := range []struct {
		argv   []string
		prompt string
		stdin  bool
	}{
		{[]string{"-p"}, "", true},
		{[]string{"-p", "-"}, "", true},
		{[]string{"-p", "--no-save"}, "", true},
		{[]string{"--no-save", "こんにちは"}, "こんにちは", false},
		{[]string{"--print", "a b", "--allowed-tools", "read_file", "--allowedTools", "x y"}, "a b", false},
		{[]string{"--", "-で始まる文"}, "-で始まる文", false},
	} {
		a, err := Parse(c.argv)
		if err != nil {
			t.Errorf("%v: %v", c.argv, err)
			continue
		}
		if a.Prompt != c.prompt || a.PromptStdin != c.stdin {
			t.Errorf("%v: 文 %q stdin=%v", c.argv, a.Prompt, a.PromptStdin)
		}
	}
	a, _ := Parse([]string{"-p", "x", "--allowed-tools", "read_file", "--allowedTools", "a b,c"})
	if !slices.Equal(a.AllowedTools, []string{"read_file", "a", "b", "c"}) {
		t.Errorf("何回も書いた・空白で区切った: %v", a.AllowedTools)
	}
}

// 引数の誤りは UsageError(終了コード 2)
func TestParseErrors(t *testing.T) {
	for _, argv := range [][]string{
		{"-p", "x", "--permission-mode", "auto"},
		{"-p", "x", "--model"},
		{"-p", "x", "--output-format", "yaml"},
		{"-p", "x", "y"},
		{"-p", "x", "--resume", "abc"},
		{"-p", "x", "--resume", "0193c3a0-0000-7000-8000-000000000000", "--no-save"},
	} {
		if _, err := Parse(argv); !IsUsage(err) {
			t.Errorf("%v: 引数の誤りになりません: %v", argv, err)
		}
	}
}

// 環境変数の代わりに書ける置き場所(0073)。--名前 値 と --名前=値 の両方
func TestParsePlaces(t *testing.T) {
	a, err := Parse([]string{"-p", "x", "--log-dir", "D:/logs", "--settings=D:/s.json", "--connection", "D:/c.json", "--sessions=D:/cs.json"})
	if err != nil {
		t.Fatal(err)
	}
	if a.LogDir != "D:/logs" || a.SettingsPath != "D:/s.json" || a.ConnPath != "D:/c.json" || a.SessionsPath != "D:/cs.json" {
		t.Errorf("置き場所: %+v", a)
	}
}
