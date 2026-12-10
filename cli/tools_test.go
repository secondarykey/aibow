package cli

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/secondarykey/aibow/config"
)

// Claude Code の名前の読み替えと、読み替えられない名前で警告して続けること(0071 の完了の条件 3)
func TestResolveToolNames(t *testing.T) {
	a, _ := Parse([]string{"-p", "x", "--allowedTools",
		"mcp__binder,mcp__memo__edit_node,Read,Grep,Glob,Edit,Write,Bash,WebSearch,get_current_time,notes,notes__list,mcp__nothing"})
	var warns []string
	r := resolveTools(a, []string{"binder", "memo", "notes"}, func(m string) { warns = append(warns, m) })
	if !r.servers["binder"] || !r.servers["notes"] || len(r.servers) != 2 {
		t.Errorf("サーバーごと: %v", r.servers)
	}
	if !r.mcpTools["memo__edit_node"] || !r.mcpTools["notes__list"] || len(r.mcpTools) != 2 {
		t.Errorf("MCP のツール1つ: %v", r.mcpTools)
	}
	want := []string{"edit_file", "get_current_time", "list_files", "read_file", "run_command", "search_files", "write_file"}
	var got []string
	for n := range r.builtin {
		got = append(got, n)
	}
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Errorf("組み込み: %v", got)
	}
	if len(warns) != 2 {
		t.Errorf("WebSearch と mcp__nothing を警告して飛ばす: %v", warns)
	}
}

// 書いたツールだけを確認せずに使う。書いていなければ組み込みの読むだけのツールだけ(0071 の決定事項 8)
func TestToolPolicy(t *testing.T) {
	def := resolveTools(Args{}, nil, func(string) {})
	if def.policy("", "read_file", false) != config.ToolAllow || def.policy("", "write_file", true) != config.ToolOff ||
		def.policy("memo", "memo__x", false) != config.ToolOff {
		t.Error("--allowedTools が無いときは、組み込みの読むだけのツールだけ")
	}
	if def.writes() {
		t.Error("既定では書けない")
	}
	a, _ := Parse([]string{"-p", "x", "--allowedTools", "Edit,memo"})
	r := resolveTools(a, []string{"memo"}, func(string) {})
	if r.policy("", "edit_file", true) != config.ToolAllow || r.policy("", "read_file", false) != config.ToolOff ||
		r.policy("memo", "memo__x", false) != config.ToolAllow {
		t.Error("書いたツールだけを許す")
	}
	if !r.writes() {
		t.Error("edit_file を許したら書ける")
	}
}

// --add-dir のフォルダ:最初のものがメイン、名前が重なれば番号を付ける、無いフォルダは引数の誤り。無ければ今いるフォルダを読むだけ
func TestFolders(t *testing.T) {
	base := t.TempDir()
	a, b := filepath.Join(base, "x", "notes"), filepath.Join(base, "y", "notes")
	for _, d := range []string{a, b} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	fs, err := folders([]string{a, filepath.Join("y", "notes")}, true, base)
	if err != nil {
		t.Fatal(err)
	}
	if len(fs) != 2 || !fs[0].Main || fs[1].Main || fs[0].Name != "notes" || fs[1].Name != "notes-2" || fs[1].Path != b || !fs[1].Writable {
		t.Errorf("フォルダ: %+v", fs)
	}
	if _, err := folders([]string{filepath.Join(base, "nothing")}, false, base); !IsUsage(err) {
		t.Errorf("無いフォルダ: %v", err)
	}
	fs, _ = folders(nil, true, base)
	if len(fs) != 1 || fs[0].Path != base || fs[0].Writable || !fs[0].Main {
		t.Errorf("今いるフォルダ: %+v", fs)
	}
}

// --mcp-config:複数のファイルを足す。同じ名前が2つ・形が違うファイルは引数の誤り
func TestLoadMCPConfigs(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	a := write("a.json", `{"mcpServers": {"binder": {"type": "stdio", "command": "binder.exe", "args": ["--mcp"]}}}`)
	b := write("b.json", `{"mcpServers": {"web": {"type": "http", "url": "http://127.0.0.1:1/mcp"}}}`)
	dup := write("dup.json", `{"mcpServers": {"binder": {"command": "other.exe"}}}`)
	broken := write("broken.json", `{"mcpServers": `)
	got, err := loadMCPConfigs([]string{a, b})
	if err != nil || len(got) != 2 || got["binder"].Command != "binder.exe" {
		t.Errorf("%v %+v", err, got)
	}
	for _, ps := range [][]string{{a, dup}, {broken}, {filepath.Join(dir, "none.json")}} {
		if _, err := loadMCPConfigs(ps); !IsUsage(err) {
			t.Errorf("%v: 引数の誤りになりません: %v", ps, err)
		}
	}
}

// Bash(go test *) は run_command のうち go test で始まるコマンドだけを許す(0076 の決定事項 11)。Bash(go test:*) も同じ意味。
// run_command は ask にし、頭で決めるのは会話の仕組み(FixedTools.Commands)。読めない形は警告して飛ばす
func TestBashRules(t *testing.T) {
	a, _ := Parse([]string{"-p", "x", "--allowedTools", "Read, Bash(go test *),Bash(go vet:*) Bash(rm) Bash()"})
	var warns []string
	r := resolveTools(a, nil, func(m string) { warns = append(warns, m) })
	if !slices.Equal(r.commands, []string{"go test *", "go vet *"}) {
		t.Errorf("頭: %v", r.commands)
	}
	if r.policy("", "run_command", true) != config.ToolAsk || r.builtin["run_command"] {
		t.Error("頭だけを許したときの run_command は ask(全部は許さない)")
	}
	if len(warns) != 2 {
		t.Errorf("Bash(rm) と Bash() を警告して飛ばす: %v", warns)
	}
	all := resolveTools(Args{AllowedSet: true, AllowedTools: []string{"Bash", "Bash(go test *)"}}, nil, func(string) {})
	if all.policy("", "run_command", true) != config.ToolAllow {
		t.Error("Bash だけなら今までどおり run_command 全部")
	}
}
