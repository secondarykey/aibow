package aibow

// fixedtools.go: その回だけのツールの決まり(aibow-cli。0071 の決定事項 19)。
//
// 画面のアプリでは、使うツールは会話の設定(使う MCP のサーバー・組み込みのツールを使うか・ツールの上書き・ワークスペース)と
// PC の既定(tools.json)で決まり、会話の設定は保存される。aibow-cli では、呼ぶ側が毎回の引数(--allowedTools・--mcp-config・--add-dir)で決め、
// それを会話に残さない(続けるときも、その回の引数で決める。決定事項 14)。なので会話の設定には書かず、ここで渡したものを見る。
//
// tools.json の形で表さないのは、「組み込みは使わない、ただし read_file は確認しない」を書けないため
// (グループの「使わない」がツールごとの扱いより強い。config の ToolPrefs.Policy)。
//
// 渡したときに変わるのは、使うフォルダ(toolFolders・workDir)・使う MCP のサーバー(usableServers)・ツールの扱い(policyOf)の3つだけ。
// プロファイルで使えないツールは、ここで許しても使えない(policyOf の 0 番のまま)。

import (
	"slices"

	"github.com/secondarykey/aibow/config"
	"github.com/secondarykey/aibow/tool"
)

// FixedTools は、その回だけのツールの決まり。
type FixedTools struct {
	// Folders は、組み込みのファイルのツールが扱うフォルダの組(空なら、作業フォルダを使うツールは出さない)
	Folders []tool.Folder
	// Servers は、使う MCP のサーバー(RemoteTools に渡したサーバーの名前)
	Servers []string
	// Policy は、ツールの扱い(off / ask / allow)。group は組み込みなら空、MCP のツールならサーバーの名前。
	// confirmable は書き換えるツール・コマンドか(tool.Confirmable。決まりの既定で確認するもの)。nil なら全部使わない
	Policy func(group, name string, confirmable bool) config.ToolPolicy
	// Commands は、run_command のうち許したコマンドの頭(許可の文字列 `go test *`。--allowedTools の Bash(go test *)。0076 の決定事項 11)。
	// Policy が run_command を ask にしたとき、区切った頭が全部ここに当たれば実行し、当たらなければ断る(聞く人がいないため)
	Commands []string
}

// PolicyFromFixed は、ツールの扱いをその回だけの決まり(SetFixedTools)で決めたこと(ToolState.From)
const PolicyFromFixed = "fixed"

// SetFixedTools は、その回だけのツールの決まりを渡す(起動のときに1回。aibow-cli)。nil なら今までどおり会話の設定で決める。
func (cs *Conversations) SetFixedTools(f *FixedTools) {
	cs.fixed = f
}

// policy は、その回だけの決まりでのツールの扱い。
func (f *FixedTools) policy(group, name string, confirmable bool) config.ToolPolicy {
	if f.Policy == nil {
		return config.ToolOff
	}
	return f.Policy(group, name, confirmable)
}

// fixedServers は、その回だけの決まりで使う MCP のサーバー(プロファイルで使えないものは外す)。
// ツールを使いすぎて、この送信の残りをツールなしで答えさせるとき(toolsStopped)は空。
func (cs *Conversations) fixedServers(set ConversationSettings) []string {
	if set.toolsStopped {
		return nil
	}
	return slices.DeleteFunc(slices.Clone(cs.fixed.Servers), func(name string) bool {
		return set.profile != nil && set.profile.Rules.offGroup(name)
	})
}
