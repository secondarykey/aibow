package cli

// tools.go: 使えるツールとフォルダと MCP のサーバーを、その回の引数から決める(決定事項 7〜9)。
//
// 決めたものは会話の仕組みに「その回だけのツールの決まり」(aibow.FixedTools)として渡し、会話の設定には書かない
// (続けるときも、その回の引数で決める。決定事項 14)。

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/secondarykey/aibow"
	"github.com/secondarykey/aibow/config"
	"github.com/secondarykey/aibow/mcp/client"
	"github.com/secondarykey/aibow/tool"
)

// claudeNames は、Claude Code のツールの名前から aibow の組み込みのツールの名前への読み替え(差し替えやすくするため。決定事項 8)。
var claudeNames = map[string]string{
	"Read":  "read_file",
	"Grep":  "search_files",
	"Glob":  "list_files",
	"Edit":  "edit_file",
	"Write": "write_file",
	"Bash":  "run_command",
}

// claudeMCPPrefix は、Claude Code の MCP のツールの名前の頭(mcp__<サーバー>__<ツール>)。
const claudeMCPPrefix = "mcp__"

// toolRules は、--allowedTools から決めた、使えるツール。
type toolRules struct {
	// defaults は --allowedTools を書かなかったか。そのときは、組み込みの読むだけのツール(決まりの既定で確認しないもの)だけを使う
	defaults bool
	builtin  map[string]bool // 組み込みのツールの名前
	servers  map[string]bool // ツールを全部使う MCP のサーバー
	mcpTools map[string]bool // MCP のツール1つ(aibow の名前。<サーバー>__<ツール>)
	// commands は、run_command のうち許したコマンドの頭(Bash(go test *) の go test *。0076 の決定事項 11)。
	// Bash だけを書けば run_command 全部(builtin)で、こちらは見ない
	commands []string
}

// resolveTools は、--allowedTools に書いた名前を、aibow のツール・MCP のサーバーにする。
// servers は --mcp-config で渡したサーバーの名前。読み替えられない名前は warn に渡して飛ばす(止めない)。
func resolveTools(a Args, servers []string, warn func(string)) toolRules {
	r := toolRules{defaults: !a.AllowedSet, builtin: map[string]bool{}, servers: map[string]bool{}, mcpTools: map[string]bool{}}
	builtins := builtinNames()
	for _, name := range a.AllowedTools {
		if !r.add(name, builtins, servers) {
			warn(fmt.Sprintf("--allowedTools の %s は aibow のツールにも、渡した MCP のサーバーにも当たらないので飛ばします", name))
		}
	}
	return r
}

// add は名前1つを読み、当たれば足す。当たらなければ false。
// 見る順は、aibow の名前(サーバーの名前・組み込みのツール・<サーバー>__<ツール>)→ Claude Code の名前。
func (r *toolRules) add(name string, builtins, servers []string) bool {
	if inner, ok := bashRule(name); ok {
		rule, err := tool.NormalizeRule(inner)
		if err != nil {
			return false
		}
		if !slices.Contains(r.commands, rule) {
			r.commands = append(r.commands, rule)
		}
		return true
	}
	if slices.Contains(servers, name) {
		r.servers[name] = true
		return true
	}
	if slices.Contains(builtins, name) {
		r.builtin[name] = true
		return true
	}
	if t, ok := mcpToolName(name, servers); ok {
		r.mcpTools[t] = true
		return true
	}
	if rest, ok := strings.CutPrefix(name, claudeMCPPrefix); ok {
		if slices.Contains(servers, rest) {
			r.servers[rest] = true // mcp__<サーバー>
			return true
		}
		for _, s := range servers {
			if tl, ok := strings.CutPrefix(rest, s+"__"); ok && tl != "" {
				r.mcpTools[client.ToolName(s, tl)] = true // mcp__<サーバー>__<ツール>
				return true
			}
		}
		return false
	}
	if b, ok := claudeNames[name]; ok {
		r.builtin[b] = true
		return true
	}
	return false
}

// bashRule は、name が Bash(<中身>) の形なら中身と true(Claude Code の許可のルールの書き方。Bash(go test *)・Bash(go test:*))。
func bashRule(name string) (string, bool) {
	inner, ok := strings.CutPrefix(name, "Bash(")
	if !ok {
		return "", false
	}
	return strings.CutSuffix(inner, ")")
}

// mcpToolName は、name が aibow の MCP のツールの名前(<サーバー>__<ツール>。mcp/client の ToolName)なら、その名前と true。
func mcpToolName(name string, servers []string) (string, bool) {
	for _, s := range servers {
		if tl, ok := strings.CutPrefix(name, client.ServerPrefix(s)+"__"); ok && tl != "" {
			return name, true
		}
	}
	return "", false
}

// builtinNames は組み込みのツールの名前(作業フォルダのツールも含む)。
func builtinNames() []string {
	var names []string
	for _, k := range aibow.BuiltinTools() {
		names = append(names, k.Name)
	}
	return names
}

// policy は、ツールの扱い。書いたツールは確認しない(allow)、書いていないツールは使わない(off)。
// 確認を待つ(ask)は返さない:非対話なので、聞いても答える人がいないため(決定事項 8)。
//
// run_command を Bash(go test *) の形でだけ許したときは ask にする。呼び出しごとに、コマンドの頭が許したものに全部当たれば実行し、
// 当たらなければ聞かずに断る(会話の仕組みの callPolicyOf が FixedTools.Commands で決める。0076 の決定事項 11)。
func (r toolRules) policy(group, name string, confirmable bool) config.ToolPolicy {
	if r.allowed(group, name, confirmable) {
		return config.ToolAllow
	}
	if group == "" && name == "run_command" && len(r.commands) > 0 {
		return config.ToolAsk
	}
	return config.ToolOff
}

func (r toolRules) allowed(group, name string, confirmable bool) bool {
	if r.defaults {
		return group == "" && !confirmable
	}
	if group == "" {
		return r.builtin[name]
	}
	return r.servers[group] || r.mcpTools[name]
}

// writes は、ファイルを書き換える組み込みのツール(write_file・edit_file など)を許したか。許していれば --add-dir のフォルダに書ける(決定事項 9)。
func (r toolRules) writes() bool {
	for _, t := range tool.FilesIn(tool.Single(os.TempDir())) {
		if _, w := t.(tool.Confirmable); w && r.builtin[t.Def().Name] {
			return true
		}
	}
	return false
}

// folders は、ファイルのツールが扱うフォルダの組(決定事項 9)。--add-dir の最初のものがメイン。
// 書けるかは writable(書き換えるツールを許したか)。--add-dir が無ければ、今いるフォルダ cwd を読むだけのメインにする。
func folders(dirs []string, writable bool, cwd string) ([]tool.Folder, error) {
	if len(dirs) == 0 {
		return []tool.Folder{{Name: folderName(cwd, nil), Path: cwd, Main: true}}, nil
	}
	var out []tool.Folder
	for i, d := range dirs {
		p := d
		if !filepath.IsAbs(p) {
			p = filepath.Join(cwd, p)
		}
		p = filepath.Clean(p)
		st, err := os.Stat(p)
		if err != nil || !st.IsDir() {
			return nil, usagef("--add-dir のフォルダがありません: %s", d)
		}
		if slices.ContainsFunc(out, func(f tool.Folder) bool { return f.Path == p }) {
			continue
		}
		out = append(out, tool.Folder{Name: folderName(p, out), Path: p, Main: i == 0, Writable: writable})
	}
	return out, nil
}

// folderName は、フォルダをモデルが呼ぶ名前(フォルダの名前。重なれば -2・-3 を付ける)。
func folderName(path string, taken []tool.Folder) string {
	base := filepath.Base(path)
	if base == "" || base == "." || base == string(filepath.Separator) || strings.HasSuffix(base, ":") || strings.HasSuffix(base, `:\`) {
		base = "folder"
	}
	name := base
	for n := 2; slices.ContainsFunc(taken, func(f tool.Folder) bool { return f.Name == name }); n++ {
		name = fmt.Sprintf("%s-%d", base, n)
	}
	return name
}

// loadMCPConfigs は --mcp-config のファイルを読み、サーバーを全部足す(決定事項 7)。形は mcp.json と同じ {"mcpServers": {...}}。
// 読めない・形が違う・同じ名前が2つあるときは引数の誤り。
func loadMCPConfigs(paths []string) (map[string]client.ServerConfig, error) {
	all := map[string]client.ServerConfig{}
	from := map[string]string{}
	for _, p := range paths {
		data, err := os.ReadFile(p)
		if err != nil {
			return nil, usagef("--mcp-config のファイルを読めません: %v", err)
		}
		var f struct {
			MCPServers map[string]client.ServerConfig `json:"mcpServers"`
		}
		if err := json.Unmarshal(data, &f); err != nil {
			return nil, usagef("--mcp-config のファイル %s を読めません(%s): %v", p, config.JSONErrorLine(data, err), err)
		}
		if err := config.CheckMCPServers(p, f.MCPServers); err != nil {
			return nil, usagef("--mcp-config: %v", err)
		}
		for _, name := range slices.Sorted(maps.Keys(f.MCPServers)) {
			if prev, ok := from[name]; ok {
				return nil, usagef("--mcp-config の MCP のサーバー %q が2つあります(%s と %s)", name, prev, p)
			}
			all[name], from[name] = f.MCPServers[name], p
		}
	}
	return all, nil
}
