package aibow

// callpolicy.go: 確認を、ツールの名前だけでなく呼び出しの中身(書き込む先・コマンドの頭)で決める(0076)。
//
// ツールの扱い(使わない / 確認する / 確認しない)は policyOf がツールの名前で決める。ここはそのあとの段で、
// 「確認する」になった呼び出しだけを、中身を見て「確認しない」に下げられるかを見る:
//
//	write_file・edit_file … worktree の会話で、書き込む先が worktree の中なら確認しない(本体に入れる前に差分の画面で見られるため)
//	run_command        … コマンドを区切った頭が、全部「許したもの」なら確認しない。1つでも「使わない」にした頭に当たれば断る
//
// 下げるのは ask → allow だけ(「使わない」はどこで決めたものでも使わない)。分からないもの(区切りに迷うコマンド)は聞く側に倒す。
// 呼ぶ前の確認(runFound)も、aibow の中の MCP のサーバーからの確認(askFor)も、同じここを通す。

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"uuid"

	"github.com/secondarykey/aibow/config"
	"github.com/secondarykey/aibow/log"
	"github.com/secondarykey/aibow/tool"
)

// worktreeWrites は、worktree の会話で、書き込む先が worktree の中なら確認しないツール(書き換えは worktree に入るため。0039・0076)。
var worktreeWrites = map[string]bool{"write_file": true, "edit_file": true}

// worktreeCommands は、worktree の会話で聞かずに通すコマンド(0076 の決定事項 7)。
// 0041 でモデルに「最後に確かめる」と頼んでいるのがこの3つ。go test のテストのコードや go build -o は worktree の外にも書けるが、
// テストのコードは worktree に書かれたもの(取り込む前に差分で見られるもの)なので、それを承知のうえで許す(2026-12-09、ユーザー)
var worktreeCommands = []string{"go build *", "go vet *", "go test *"}

// callPolicy は、呼び出し1回の扱い(policyOf のあとに中身で決めた結果)。
type callPolicy struct {
	policy config.ToolPolicy // off / ask / allow
	// why は、allow なら確認しなかった理由(カードに出す1行。ツールの扱いが初めから「確認しない」なら空)、
	// off なら断ったときにモデルに返す文
	why string
	// byHead は、「今後も同じ」がコマンドの頭に効くか(run_command)。heads は、まだ許していない頭(ask のときのカードの効く先)
	byHead bool
	heads  []string
	// confirm は、off で断ったときにカードに残す答え(どの範囲で「使わない」にしたか)
	confirm *Confirmation
}

// isCommandTool は、頭で確認を決めるツールか(組み込みの run_command だけ。MCP のサーバーのシェルのツールは、引数の形が分からないので入れない。決定事項 C)。
func isCommandTool(t tool.Tool) bool {
	_, remote := t.(tool.Remote)
	return !remote && t.Def().Name == "run_command"
}

// callPolicyOf は、会話 conv(設定 set)で、ツール t を引数 args で呼ぶときの扱いを決める(決定事項 8)。
func (cs *Conversations) callPolicyOf(ctx context.Context, conv uuid.UUID, set ConversationSettings, t tool.Tool, args tool.Args) callPolicy {
	name := t.Def().Name
	command := isCommandTool(t)
	// 確認のカードで「この返事の間」と答えたツール(0051 の決定事項 11)。run_command はツールではなく頭で覚えるので、ここには入らない
	if !command {
		switch cs.replyPolicy(ctx, conv, name) {
		case config.ToolOff:
			return callPolicy{policy: config.ToolOff, why: replyOffText, confirm: &Confirmation{Remember: config.ToolOff, ForReply: true}}
		case config.ToolAllow:
			return callPolicy{policy: config.ToolAllow, why: "この返事の間は確認しないと答えています"}
		}
	}
	base := cs.toolPolicy(set, t)
	if base != config.ToolAsk {
		return callPolicy{policy: base}
	}
	if command {
		return cs.commandPolicy(ctx, conv, set, args)
	}
	_, remote := t.(tool.Remote)
	// 会話の上書きで「確認する」を選んだものは、その会話でわざわざ選んだものなので下げない(決定事項 2)
	if !remote && worktreeWrites[name] && set.ToolPolicies[name] != config.ToolAsk && cs.inWorktree(set, args) {
		return callPolicy{policy: config.ToolAllow, why: "worktree の中なので確認しませんでした"}
	}
	return cs.asked(callPolicy{policy: config.ToolAsk}, "")
}

// asked は、ask のままのときの扱い。その回だけの決まり(aibow-cli)では聞く人がいないので断る(0071 の決定事項 8)。
func (cs *Conversations) asked(p callPolicy, what string) callPolicy {
	if cs.fixed == nil {
		return p
	}
	if what == "" {
		what = "このツールの呼び出し"
	}
	return callPolicy{policy: config.ToolOff, why: errorPrefix + what + "は許されていないため実行していません(aibow-cli の --allowedTools で許したものだけを使えます)"}
}

// inWorktree は、worktree の会話で、呼び出しが worktree の中(メインのフォルダ)を扱うか。
// 引数 folder を省いたか、メインのフォルダの名前を書いたとき(worktree はメインのフォルダを置き換える。名前は変えない。0039)。
// worktree を作れない状態(リポジトリでない・git が無い)では false(本体を直接扱うので)。
func (cs *Conversations) inWorktree(set ConversationSettings, args tool.Args) bool {
	if cs.fixed != nil || !cs.worktreeMode(set) {
		return false
	}
	return cs.mainFolderArg(set, args)
}

// mainFolderArg は、引数 folder がメインのフォルダを指すか(省いたか、メインの名前)。
func (cs *Conversations) mainFolderArg(set ConversationSettings, args tool.Args) bool {
	ws, ok := cs.workspaces.Get(set.Workspace)
	if !ok {
		return false
	}
	folder := args.String("folder")
	return folder == "" || strings.EqualFold(folder, ws.MainFolder().Name)
}

// commandPolicy は、run_command の呼び出しを、コマンドの頭で決める(決定事項 3〜7)。
func (cs *Conversations) commandPolicy(ctx context.Context, conv uuid.UUID, set ConversationSettings, args tool.Args) callPolicy {
	parts := tool.SplitCommand(args.String("command"))
	reply := cs.replyRules(ctx, conv)
	// 1つでも「使わない」にした頭に当たれば、聞かずに断る(この返事の間 → この会話の間の順に見る)
	for _, seg := range parts.Segments {
		if rule, ok := matchRule(reply, seg, config.ToolOff); ok {
			return offByHead(rule, true)
		}
		if rule, ok := matchRule(set.CommandRules, seg, config.ToolOff); ok {
			return offByHead(rule, false)
		}
	}
	p := callPolicy{policy: config.ToolAsk, byHead: true}
	var why []string
	var fixed []string
	if cs.fixed != nil {
		fixed = cs.fixed.Commands
	}
	worktree := cs.inWorktree(set, args)
	for _, seg := range parts.Segments {
		head := tool.CommandHead(seg)
		switch {
		case hasRule(reply, seg):
			why = append(why, fmt.Sprintf("%s はこの返事の間は許しています", head))
		case hasRule(set.CommandRules, seg):
			why = append(why, fmt.Sprintf("%s はこの会話で許しています", head))
		case slices.ContainsFunc(fixed, func(r string) bool { return tool.RuleMatches(r, seg) }):
			why = append(why, fmt.Sprintf("%s は --allowedTools で許しています", head))
		case worktree && slices.ContainsFunc(worktreeCommands, func(r string) bool { return tool.RuleMatches(r, seg) }):
			why = append(why, fmt.Sprintf("worktree では %s を確認しません", head))
		default:
			if !slices.Contains(p.heads, head) {
				p.heads = append(p.heads, head)
			}
		}
	}
	if len(parts.Segments) > 0 && len(p.heads) == 0 && parts.Ask == "" {
		return callPolicy{policy: config.ToolAllow, why: joinReasons(why)}
	}
	if parts.Ask != "" {
		log.Infof("コマンド %q は確認します(%s)", args.String("command"), parts.Ask)
	}
	what := "このコマンド"
	if parts.Ask != "" {
		what = "このコマンド(" + parts.Ask + ")"
	}
	return cs.asked(p, what)
}

// joinReasons は、確認しなかった理由を1行にする(同じものは1つにまとめる)。
func joinReasons(why []string) string {
	return strings.Join(slices.Compact(why), "。")
}

// offByHead は、頭ごとに「使わない」にしたコマンドを、聞かずに断るときの扱い。文の中でどのコマンドかが分かるようにする(決定事項 6)。
func offByHead(rule string, forReply bool) callPolicy {
	head, _ := tool.RuleHead(rule)
	return callPolicy{
		policy:  config.ToolOff,
		why:     headOffText(head),
		byHead:  true,
		confirm: &Confirmation{Remember: config.ToolOff, ForReply: forReply, Heads: []string{head}},
	}
}

// headOffText は、「使わない」にした頭のコマンドが呼ばれたときに、モデルに返す結果(replyOffText と同じ形)。
func headOffText(head string) string {
	return fmt.Sprintf("ユーザーは %s で始まるコマンドを使わないよう求めています。このコマンドを使わずに答えてください", head)
}

// matchRule は、rules のうち、扱いが want で、区切った1つのコマンド seg に当たるもの。
func matchRule(rules map[string]config.ToolPolicy, seg []string, want config.ToolPolicy) (string, bool) {
	for _, rule := range slices.Sorted(maps.Keys(rules)) {
		if rules[rule] == want && tool.RuleMatches(rule, seg) {
			return rule, true
		}
	}
	return "", false
}

// hasRule は、rules のうち許した(allow)ものが seg に当たるか。
func hasRule(rules map[string]config.ToolPolicy, seg []string) bool {
	_, ok := matchRule(rules, seg, config.ToolAllow)
	return ok
}

// keptRules は、会話の設定の画面から来たコマンドの許可 next のうち、保存してあるもの stored にあるものだけを残す。
// 画面では消すことしかできない(許可は確認のカードで、そのコマンドを一度見てから足す。決定事項 5・9)。
func keptRules(stored, next map[string]config.ToolPolicy) map[string]config.ToolPolicy {
	var out map[string]config.ToolPolicy
	for rule, p := range stored {
		if _, ok := next[rule]; !ok {
			continue
		}
		if out == nil {
			out = map[string]config.ToolPolicy{}
		}
		out[rule] = p
	}
	return out
}

// SetCommandRules は、会話 id で、コマンドの頭 heads のこれから先の扱いを policy(allow / off)にして保存する(確認のカードの「この会話の間」)。
// ツールの名前ごとの上書き(SetToolPolicy)と同じく、会話の設定を丸ごと書き戻さない(画面が持っている設定と関係なく、すぐ効く)。
func (cs *Conversations) SetCommandRules(ctx context.Context, id uuid.UUID, heads []string, policy config.ToolPolicy) error {
	if policy != config.ToolAllow && policy != config.ToolOff {
		return fmt.Errorf("コマンドの扱い %q は知らない値です(allow か off)", policy)
	}
	c, err := cs.store.ConversationOnly(ctx, id)
	if err != nil {
		return err
	}
	set := c.Settings.normalized()
	set.CommandRules = maps.Clone(set.CommandRules)
	if set.CommandRules == nil {
		set.CommandRules = map[string]config.ToolPolicy{}
	}
	for _, h := range heads {
		set.CommandRules[tool.CommandRule(h)] = policy
	}
	c.Settings = set
	return cs.store.UpdateConversation(ctx, c)
}

// headsLabel は、頭の並びをログ・文に書く形(「go build・go test」)。
func headsLabel(heads []string) string {
	return strings.Join(heads, "・")
}
