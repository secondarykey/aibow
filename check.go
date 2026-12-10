package aibow

// check.go: 返事を書き終えたら、アプリが go build・go test を動かし、落ちたら結果を渡して直させる(0078)。
//
// エージェントのループ(agent.go の runRound。生成 → ツール → 生成…、ツールを呼ばずに答えたら終わり)の外側に、もう1つループを置く:
//
//	1. ループを回す(モデルが答えるまで)
//	2. その回で worktree のファイルを書き換えていて、worktree の直下に go.mod があれば、決まったコマンドを動かす
//	3. 通ったら終わり。落ちたら、結果を「確認」の発言(役割は user)として足して、1 に戻る(直しの回)
//	4. 直しは2回まで(確認は1回の送信で3回まで)。3回目も落ちたら、落ちた結果を残して止める
//
// Claude Code の hooks(Stop のフックが終わりを止めて続けさせる)や、CI が落ちたら直す、と同じ考え方。
// 確かめるかどうかをモデルに任せず、アプリが確かめて結果を突きつける。
//
// 落ちた結果は、アプリがモデルの代わりに run_command を呼んだことにはせず、user の発言として渡す(決定事項 3)。
// モデルが書いていない呼び出しを履歴に作らないため。小さいモデルは user の頼みのほうが素直に聞く。
// 確認はモデルのツール呼び出しではないので、ツールの 20 回には数えず、確認の扱い(callPolicyOf)も通さない(決定事項 F)。

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"
	"uuid"

	"github.com/secondarykey/aibow/format"
	"github.com/secondarykey/aibow/log"
	"github.com/secondarykey/aibow/tool"
)

const (
	// maxChecks は、1回の送信で確認を動かす回数の上限(直しは maxChecks - 1 回。決定事項 4)。
	// 小さいモデルは同じ直し方を繰り返しやすいので、何回も回さない
	maxChecks = 3

	// checkCommand は、確認で動かすコマンド(決定事項 2。コードの中に固定)。
	// go build を足すのは、テストのファイルの無いパッケージのコンパイルエラーも拾うため
	checkCommand = "go build ./... && go test ./..."
)

// checkShell は、確認のコマンドを動かす(テストで差し替える。本物の go を呼ばないように)。
// 出力・終了コードと、止められたとき(時間切れ・停止)の ctx のエラーを返す
var checkShell = tool.Shell

// lookGo は、go が PATH にあるかを確かめる(テストで差し替える)。
var lookGo = func() error {
	_, err := exec.LookPath("go")
	return err
}

// Check は、確認1回の記録(StoredMessage.Check。決定事項 H)。
type Check struct {
	Command string  `json:"command"`           // 動かしたコマンド
	Passed  bool    `json:"passed"`            // 通った(終了コードが 0)
	Code    int     `json:"code"`              // 終了コード(時間切れ・起動できなかったときは -1)
	Sec     float64 `json:"sec"`               // かかった秒数
	Round   int     `json:"round"`             // 1回の送信の中で何回目の確認か(1〜maxChecks)
	Timeout bool    `json:"timeout,omitempty"` // 時間の上限(120 秒)で止めた
	// Skipped は、go が見つからないため確かめていない(決定事項 G。直しても通らないので、モデルには渡さずに止める)
	Skipped bool `json:"skipped,omitempty"`
	// Stopped は、落ちたまま止めた(直しの上限。決定事項 K。画面のカードの1行目に出す)
	Stopped bool `json:"stopped,omitempty"`
}

// Failed は、落ちた確認か(モデルに渡す確認。通ったもの・確かめていないものは渡さない)。
func (c *Check) Failed() bool {
	return c != nil && !c.Passed && !c.Skipped
}

// checkDir は、会話 conv で確認を動かすフォルダ(worktree のメインのフォルダ)。確認しない会話なら空。
// 回すのは、この PC で worktree を作った会話で、その直下に go.mod があるときだけ(決定事項 1・2・P)
func (cs *Conversations) checkDir(set ConversationSettings) string {
	if cs.fixed != nil { // aibow-cli は worktree を作らない(作っていても確かめない。決定事項 P)
		return ""
	}
	wt, ok := cs.worktreeOf(set)
	if !ok {
		return ""
	}
	if _, err := os.Stat(filepath.Join(wt.Path, "go.mod")); err != nil {
		return "" // Go 以外は今回は回さない
	}
	return wt.Path
}

// wroteWorktree は、ツールの呼び出し c(結果 res)で、worktree のファイルを書き換えたか(決定事項 A)。
// write_file・edit_file がエラーでなく実行され、書き込む先がメインのフォルダ(= worktree)だったとき。
// run_command でファイルを変えたもの(sed・gofmt -w など)はコマンドから分からないので数えない。MCP のサーバーのツールも数えない
func (cs *Conversations) wroteWorktree(set ConversationSettings, c format.ToolCall, res StoredMessage) bool {
	r := res.ToolResult
	if !worktreeWrites[c.Name] || r == nil || r.Error || r.Server != "" {
		return false
	}
	if r.Confirm != nil && !r.Confirm.Approved { // 拒否された・聞かずに断った(実行していない)
		return false
	}
	if _, ok := cs.worktreeOf(set); !ok {
		return false
	}
	folder := ""
	for _, a := range c.Args {
		if a.Name == "folder" {
			folder = a.Value
		}
	}
	return cs.mainFolderArg(set, tool.Args{"folder": folder})
}

// runCheck は、確認を1回動かして、結果を確認の発言として保存する(round は何回目か)。
// 止められた(停止・アプリの終了)ときは何も保存せずに nil を返す。
func (cs *Conversations) runCheck(ctx context.Context, conv Conversation, dir string, round int, emit func(ChatEvent)) (*StoredMessage, error) {
	log.Infof("会話 %s: 返事のあとの確認(%d 回目)を始めます: %s", conv.ID, round, checkCommand)
	emit(ChatEvent{ConversationID: conv.ID, Type: "check_start", Text: checkCommand})
	c := &Check{Command: checkCommand, Round: round, Code: -1}
	var content string
	if err := lookGo(); err != nil {
		c.Skipped = true
		content = "go が見つからないため確かめていません(PATH に go がありません)"
		log.Infof("会話 %s: go が見つからないため、確認をしません", conv.ID)
	} else {
		// 実行中の出力は、ツールのカードと同じく tool_output で流す(0077。画面は実行中の確認のカードに足す。決定事項 N)
		octx, stopOutput := toolOutput(ctx, conv.ID, emit)
		start := time.Now()
		out, code, err := checkShell(octx, dir, checkCommand)
		stopOutput()
		c.Sec = time.Since(start).Seconds()
		switch {
		case ctx.Err() != nil:
			return nil, nil // 停止された。確認のカードは出さない(画面は done で作り直す)
		case errors.Is(err, context.DeadlineExceeded):
			c.Timeout = true
		case err != nil:
			out = err.Error() // 起動できなかった(落ちた扱い。決定事項 G)
		default:
			c.Code, c.Passed = code, code == 0
		}
		if out == "" {
			out = "(出力なし)"
		}
		content = out
		if !c.Passed {
			c.Stopped = round >= maxChecks
			content = checkFailedText(c, out)
		}
		cs.logCheck(conv.ID, c)
	}
	m := StoredMessage{ID: uuid.NewV7(), ConversationID: conv.ID, Role: "user", Content: content, Check: c, CreatedAt: time.Now()}
	if err := cs.save(ctx, m, ""); err != nil {
		return nil, err
	}
	emit(ChatEvent{ConversationID: conv.ID, Type: "check_result", Message: &m})
	return &m, nil
}

// checkFailedText は、落ちた確認でモデルに渡す文(決定事項 I。作業の決まりと同じく英語)。
// 最後の直しの回(3回目の確認の前)にも同じ文を使う(「最後です」とは書かない)
func checkFailedText(c *Check, out string) string {
	why := fmt.Sprintf("exit code %d", c.Code)
	switch {
	case c.Timeout:
		why = "it did not finish within 120 seconds"
	case c.Code < 0:
		why = "it could not be run"
	}
	return fmt.Sprintf("The check `%s` failed (%s). Fix the code so that the check passes. Do not edit tests to make them pass.\n\n%s", c.Command, why, out)
}

// logCheck は、確認の結果をログに1行出す(決定事項 O。出力はログに出さない)。
func (cs *Conversations) logCheck(conv uuid.UUID, c *Check) {
	switch {
	case c.Passed:
		log.Infof("会話 %s: 確認(%d 回目)が通りました(%.1f 秒)", conv, c.Round, c.Sec)
	case c.Timeout:
		log.Infof("会話 %s: 確認(%d 回目)が時間の上限で止まりました(%.1f 秒)", conv, c.Round, c.Sec)
	default:
		log.Infof("会話 %s: 確認(%d 回目)が落ちました(終了コード %d・%.1f 秒)", conv, c.Round, c.Code, c.Sec)
	}
	if c.Stopped {
		log.Infof("会話 %s: 直しは %d 回までなので、確認が落ちたまま止めます", conv, maxChecks-1)
	}
}
