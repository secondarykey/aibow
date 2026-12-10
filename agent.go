package aibow

// agent.go: エージェントループ。「生成する → ツールを実行する → 結果を渡してもう一度生成する」の繰り返し。
//
// モデルはツールを実行できない。返事の中に「このツールをこの引数で呼びたい」と書いて止まるだけ。
// アプリがそれを読み取って実行し、結果を発言として足して、もう一度モデルに続きを書かせる。
// これを、モデルがツールを呼ばずに答えを書き終えるまで繰り返すのが「エージェント」の中身:
//
//	1. 生成する(毎回、会話の上限に収める準備 = compact を通す。ツールの結果でプロンプトが伸びるため。
//	   今の組の中の古い一歩も、水位を超えたら縮める。elide.go)
//	2. 返事(答え・思考・ツール呼び出し・統計)を保存する
//	3. ツール呼び出しが無ければ終わり
//	4. あれば順に実行し、結果を role tool の発言として保存する
//	5. 1 に戻る
//
// ここは書式(<tool_call> など)を知らない。呼び出しは Generator が ToolCall に読み取って渡してくる。
//
// 失敗しても送信は止めない。ツールのエラー・知らないツール・引数の間違い・書式の崩れは、
// 「エラー: …」という結果としてモデルに返し、モデル自身に立て直させる(小さいモデルは書式を崩しがちなので大事)。

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
	"uuid"

	"github.com/secondarykey/aibow/config"
	"github.com/secondarykey/aibow/format"
	"github.com/secondarykey/aibow/log"
	"github.com/secondarykey/aibow/tool"
)

const (
	// maxToolCalls は1回の送信でツールを実行する回数の上限。モデルが同じ呼び出しを繰り返して終わらないのを防ぐ。
	// コーディング(読む → 直す → 動かす)は回数がかさむので 20 回(0004 では 8 回だった。停止ボタンでも止められる)
	maxToolCalls = 20

	// maxBrokenRounds は、呼び出しが全部「読み取れない呼び出し」だった回が続いてよい数。これを超えたら止める。
	// 書式の崩れは maxToolCalls に数えない(立て直しの機会を減らさないため)ので、モデルが同じ崩れ方を繰り返すと
	// 終わらなくなる(2026-10-16 に起きた。答えの中の `<tool_call>` を呼び出しと読んでいた)。立て直せるのはふつう1〜2回なので 3 回
	maxBrokenRounds = 3
)

// allBroken は、呼び出しが全部、書式が崩れて読み取れなかったものかを返す。
func allBroken(calls []format.ToolCall) bool {
	for _, c := range calls {
		if c.Error == "" {
			return false
		}
	}
	return len(calls) > 0
}

// toolTimeout はツール1回の実行の時間の上限(テストで短くするので変数にしている)。
// 上限を自分で決めるツール(tool.TimeLimiter。run_command は 120 秒)は、そちらを使う
var toolTimeout = 10 * time.Second

// stopGrace は、時間切れ・停止のあと、ツールが後片付けをして返ってくるのを待つ時間。
// run_command は子プロセスを止めてから「ここまでの出力」を返すので、それを受け取れるように少し待つ
var stopGrace = 5 * time.Second

// errorPrefix はツールの結果がエラーのときに、結果の文の先頭に付ける。
const errorPrefix = "エラー: "

// runTurn は、保存済みのユーザーの発言(history の最後)への返事を、ツールを呼ばなくなるまで生成する。
// 保存した最後の返事を返す(何も生成しなかったら nil)。途中で止めたときは、その理由をエラーで返す。
//
// worktree の会話でファイルを書き換えたら、答えたあとにアプリが go build・go test を動かし、落ちたら結果を渡して
// もう一周させる(0078。check.go)。直しは maxChecks - 1 回まで。ツールの 20 回の上限は、直しの回ごとに数え直す(決定事項 4)
func (cs *Conversations) runTurn(ctx context.Context, conv Conversation, history []StoredMessage, emit func(ChatEvent)) (*StoredMessage, error) {
	var last *StoredMessage
	for round := 1; ; round++ {
		end, err := cs.runRound(ctx, conv, history, round > 1, emit)
		history = end.history
		if end.last != nil {
			last = end.last
		}
		// 止められた・エラーで止まったときは、確かめない(決定事項 B)
		if err != nil || !end.answered {
			return last, err
		}
		if end.forced {
			break // ツールを見せずに答えさせた回で終わったときも確かめない(決定事項 B)
		}
		dir := ""
		if end.wrote {
			dir = cs.checkDir(conv.Settings)
		}
		if dir == "" {
			if round > 1 {
				// 直しの回で何も書き換えなかった。確かめても同じ結果になるだけなので止める(決定事項 C。前の回の確認のカードが残る)
				log.Infof("会話 %s: 直しの回でファイルが書き換えられなかったので、確認をやめました", conv.ID)
				emit(ChatEvent{ConversationID: conv.ID, Type: "notice",
					Text: "直しの返事でファイルが書き換えられなかったので、go build・go test は前の確認で落ちたまま止めました"})
			}
			break
		}
		m, err := cs.runCheck(ctx, conv, dir, round, emit)
		if err != nil || m == nil {
			return last, err // m == nil: 確認の途中で止められた
		}
		if !m.Check.Failed() || m.Check.Stopped {
			break // 通った・確かめていない・落ちたまま止めた(決定事項 G・K)
		}
		history = append(history, *m) // 落ちた結果を渡して、直させる
	}

	// 返事が増えたあとのメーター。次の送信では、この返事もモデルに渡る(止められたあとも出すので、止める合図は外して読む)
	if u, err := cs.usage(context.WithoutCancel(ctx), conv, forModel(history)); err == nil {
		cs.emitUsage(emit, conv.ID, u)
	}
	return last, nil
}

// roundEnd は、エージェントのループ1周(runRound)の終わり方。
type roundEnd struct {
	last     *StoredMessage  // 保存した最後の返事(何も生成しなかったら nil)
	history  []StoredMessage // 返事とツールの結果を足した履歴
	answered bool            // ツールを呼ばずに答えて終わった(止められた・エラーで止まったときは false)
	forced   bool            // 答えたのは、ツールを見せずに答えさせた回だった(0028・0040 の上限。0078 の決定事項 B)
	wrote    bool            // この周で worktree のファイルを書き換えた(0078 の決定事項 A)
}

// runRound は、エージェントのループを1周回す(ツールを呼ばずに答えるまで)。fix なら、確認が落ちたあとの直しの回(0078)。
// ツールの回数・同じ呼び出しの数え方・ツールを見せずに答えさせる理由は、周ごとに数え直す
func (cs *Conversations) runRound(ctx context.Context, conv Conversation, history []StoredMessage, fix bool, emit func(ChatEvent)) (end roundEnd, err error) {
	var last *StoredMessage
	defer func() { end.last, end.history = last, history }()
	calls := 0  // この周でツールを実行した回数
	broken := 0 // 呼び出しが全部読み取れなかった回が、いくつ続いているか
	var failed repeatedFailure
	var repeated repeatedCall
	// finish は、次の生成でツールを見せず、ここまでに分かったことで答えさせる理由(keepGoing なら普段どおり)。
	// 会話の上限の残りが無い(0025 の決定事項 11)・同じ呼び出しが続いた(0028)
	finish := keepGoing
	for round := 1; ; round++ {
		// 1. モデルに渡す内容を決める。2回目からは、ツールの結果を足しても収まるかを先に確かめる。
		// その前に、今の組が水位を超えていれば古い一歩を縮める(0040。elide.go)。
		// 直しの周の1回目も同じ(落ちた確認の発言を足したので。0078)
		if round > 1 || fix {
			var err error
			if history, err = cs.elideOld(ctx, conv, history, nil, emit); err != nil {
				return end, err
			}
			if err := cs.checkFits(conv.Settings, history); err != nil {
				what := "ツールの結果"
				if round == 1 {
					what = "go build・go test の結果"
				}
				return end, fmt.Errorf("%sを足すと会話の上限を超えるため、ここで止めました。%w", what, err)
			}
		}
		p, err := cs.prepare(ctx, conv, history, emit)
		if err != nil {
			if ctx.Err() != nil { // 止められた(アプリの終了など)ときは、エラーを出さずに終わる
				return end, nil
			}
			return end, err
		}
		if round == 1 && !fix {
			cs.logSystemParts(conv) // 送信ごとに1回(モデルが読み込めているのが分かってから数える)
		}
		cs.emitUsage(emit, conv.ID, p.usage(history, cs.limitsOf(conv.Settings).history))

		// 2. 生成して保存する
		messages := p.messages
		if finish != keepGoing {
			// ツールを外すだけでは、小さいモデルは前の回の呼び出しをまねてまた呼ぶ(2026-10-26、12-4 の試し)。
			// この回だけ、最後に「答えて」の頼みを足す(保存しない。次の送信のモデルには渡らない)
			messages = append(slices.Clip(messages), format.Message{Role: "user", Content: finish.note(repeated.call)})
		}
		r, err := cs.generate(ctx, conv, messages, emit)
		if err != nil || r == nil {
			return end, err // r == nil: 何も生成されなかった(すぐに停止した、など)
		}
		if err := cs.save(ctx, *r, ""); err != nil {
			return end, err
		}
		last = r
		history = append(history, *r)
		emit(ChatEvent{ConversationID: conv.ID, Type: "reply", Reply: r})

		// 3. ツールを呼んでいなければ終わり
		if len(r.ToolCalls) == 0 {
			break
		}
		if finish != keepGoing {
			// ツールを見せずに頼んだのに呼んだ(書式をまねした、など)。実行しても、また同じことになるだけなので止める
			return end, finish.refused(repeated.call)
		}

		// 4. 順に実行して、結果を保存する。上限を超えた分・止められた後の分は、実行せずにその旨を結果にする
		// (どの呼び出しにも必ず結果がある形にしておくと、次の送信でモデルに渡す履歴が崩れない)
		overLimit := false
		for _, c := range r.ToolCalls {
			var res StoredMessage
			switch {
			case ctx.Err() != nil:
				res = toolMessage(conv.ID, c, errorPrefix+"停止されたため実行していません", true, 0)
			case calls >= maxToolCalls:
				overLimit = true
				res = toolMessage(conv.ID, c, fmt.Sprintf("%s1回の送信で実行できるツールは %d 回までのため、実行していません", errorPrefix, maxToolCalls), true, 0)
			default:
				if c.Error == "" {
					calls++ // 書式の崩れは実行していないので数えない(立て直しの機会を減らさないため)
				}
				emit(ChatEvent{ConversationID: conv.ID, Type: "tool_start", ToolCall: &c})
				res = cs.runTool(ctx, conv, c, emit)
				if cs.wroteWorktree(conv.Settings, c, res) {
					end.wrote = true // 答えたあとに go build・go test で確かめる(0078)
				}
				var full bool
				var err error
				// 結果を足すと水位を超えるなら、先に古い一歩を縮める(0040)→ それでも入らなければ切る(fitResult)→ それでも駄目なら渡さない(noRoomLeft)
				if history, err = cs.elideOld(ctx, conv, history, []StoredMessage{res}, emit); err != nil {
					return end, err
				}
				if res, full, err = cs.fitResult(conv.Settings, history, res); err != nil {
					return end, err
				}
				if full {
					finish = noRoomLeft
				}
				if c.Error == "" { // 書式の崩れは maxBrokenRounds で止める
					failed.note(c, res)
				}
				repeated.note(c)
			}
			if err := cs.save(ctx, res, ""); err != nil {
				return end, err
			}
			history = append(history, res)
			emit(ChatEvent{ConversationID: conv.ID, Type: "tool_result", Message: &res})
		}

		// 5. 止められた・上限に達した・崩れた呼び出しが続いたら、もう生成しない。そうでなければ結果を渡して続きを書かせる
		if ctx.Err() != nil {
			return end, nil
		}
		if overLimit {
			return end, fmt.Errorf("1回の送信で実行できるツール(%d 回)を超えたため、止めました。続けるときは、もう一度送信してください", maxToolCalls)
		}
		if err := failed.stop(); err != nil {
			log.Warn(err.Error())
			return end, err
		}
		if finish == keepGoing && repeated.twice {
			finish = repeatedCalls // 同じ回に残りも無くなったら、そちらを使う(もう読めない、のほうが答えに要ることなので。0028 の決定事項 9)
		}
		if finish != keepGoing {
			// この送信の残りだけ、ツールを使わない設定にする(保存はしない)。プロンプトからツールの説明も外れるので、その分も空く
			log.Infof("会話 %s: %s、次はツールを見せずに答えさせます", conv.ID, finish.reason(repeated.call))
			conv.Settings.BuiltinOff, conv.Settings.MCPServers, conv.Settings.toolsStopped = true, nil, true
		}
		if allBroken(r.ToolCalls) {
			broken++
		} else {
			broken = 0
		}
		if broken >= maxBrokenRounds {
			log.Warnf("ツールの呼び出しを %d 回続けて読み取れなかったので止めました", broken)
			// 画面ではこのエラーの横に「作り直す」が出る(0048 の D8)。作り直すは崩れた返事を消してから作るので、崩れた返事はもうモデルに渡らない
			return end, fmt.Errorf("ツールの呼び出しを %d 回続けて読み取れなかったので、止めました。"+
				"横の「再生成」を押すか、頼み方を変えて再送信してください。何度も続くときは、大きいモデル(9B など)に切り替えてください", broken)
		}
	}
	end.answered, end.forced = true, finish != keepGoing
	return end, nil
}

// runTool はツールを1つ実行して、結果の発言(role tool)を作る。失敗もエラーの結果として返す。
//
// 書き換えるツール(tool.Confirmable)は、実行する前にユーザーの確認を待つ。
// 拒否されたら実行せず、「ユーザーが実行を拒否しました。理由: …」を結果としてモデルに返す(ループは続ける。
// 失敗しても送信は止めない、と同じ考え方で、モデルに別のやり方を考えさせる)。
//
// ツールの扱いは、呼ぶたびに会話の設定を読み直して決める。送信の途中(ループの中)で会話の上書きが変わっても
// (確認のカードの「この会話では今後聞かない」など。0010)、次の呼び出しから効くように。
func (cs *Conversations) runTool(ctx context.Context, conv Conversation, c format.ToolCall, emit func(ChatEvent)) StoredMessage {
	if fresh, err := cs.loadOnly(ctx, conv.ID); err == nil {
		conv.Settings = fresh.Settings
	}
	t, args, err := cs.lookupTool(conv.Settings, c)
	if err != nil {
		return toolMessage(conv.ID, c, errorPrefix+err.Error(), true, 0)
	}
	// worktree で作業する会話で、初めてメインのフォルダを書き換えるなら、その前に worktree を作る(0039)。
	// 作ったらツールを作り直す(メインのフォルダのパスが worktree に変わるため)
	var notice string
	if cs.needsWorktree(conv.Settings, t, args) {
		if notice, err = cs.ensureWorktree(ctx, conv.Settings, emit); err != nil {
			return toolMessage(conv.ID, c, errorPrefix+err.Error(), true, 0)
		}
		if t, args, err = cs.lookupTool(conv.Settings, c); err != nil {
			return toolMessage(conv.ID, c, errorPrefix+err.Error(), true, 0)
		}
	}
	octx, stopOutput := toolOutput(ctx, conv.ID, emit)
	res := cs.runFound(octx, conv, c, t, args, emit)
	stopOutput()
	if r, ok := t.(tool.Remote); ok {
		res.ToolResult.Server = r.Server() // どの MCP のサーバーが実行したか(画面のカードに出す)
	}
	res.ToolResult.Notice = notice
	return res
}

// toolOutput は、ツールの実行中の出力(run_command の出力・MCP のサーバーの進み具合の文)を、
// tool_output のイベントにする書き先を ctx に入れる(0077)。返す関数を呼んだあとに届いた分は捨てる。
//
// 途中の出力は画面に見せるだけで、モデルに渡さず、保存もしない(結果は今までどおり tool_result で届く)。
// 書き先はツールの側の goroutine(コマンドの出力をまとめる係・MCP の通知を受ける係)から呼ばれるので、
// 送るのを1つずつにし、ツールが時間切れのあとも動いていたときに、次のツールのカードへ出さないよう止める。
// ログには出さない(0.5 秒ごとに来るため。決定事項 11)
func toolOutput(ctx context.Context, conv uuid.UUID, emit func(ChatEvent)) (context.Context, func()) {
	var mu sync.Mutex
	stopped := false
	w := func(text string) {
		mu.Lock()
		defer mu.Unlock()
		if !stopped && text != "" {
			emit(ChatEvent{ConversationID: conv, Type: "tool_output", Text: text})
		}
	}
	return tool.WithOutput(ctx, w), func() {
		mu.Lock()
		defer mu.Unlock()
		stopped = true
	}
}

// runFound は、見つかったツールを(確認が要るなら確認してから)実行する。
// 確認するかは、ツールの扱い(policyOf)と呼び出しの中身(書き込む先・コマンドの頭。callPolicyOf。0076)で決める。
func (cs *Conversations) runFound(ctx context.Context, conv Conversation, c format.ToolCall, t tool.Tool, args tool.Args, emit func(ChatEvent)) StoredMessage {
	var conf *Confirmation
	var err error
	cp := cs.callPolicyOf(ctx, conv.ID, conv.Settings, t, args)
	if cp.policy == config.ToolOff {
		// 「この返事の間は拒否」と答えたツール(0051 の決定事項 11)・「使わない」にしたコマンドの頭(0076)・aibow-cli で許していないコマンド
		log.Noticef("ツール %s を聞かずに断ります(%s。会話 %s)", c.Name, strings.TrimPrefix(cp.why, errorPrefix), conv.ID)
		res := toolMessage(conv.ID, c, cp.why, strings.HasPrefix(cp.why, errorPrefix), 0)
		res.ToolResult.Confirm = cp.confirm
		return res
	}
	_, self := t.(tool.SelfConfirming)
	if cp.policy == config.ToolAllow {
		cs.logUnasked(conv.ID, t, cp, self)
	}
	if cp.policy == config.ToolAsk && !self {
		ct, ok := t.(tool.Confirmable)
		if !ok {
			ct = argsPreview{t} // 確認の内容を作れないツール(読むだけのツールを「確認する」にしたとき)は、引数を見せる
		}
		if conf, err = cs.confirm(ctx, conv.ID, c, ct, args, cp, emit); err != nil {
			return toolMessage(conv.ID, c, errorPrefix+err.Error(), true, 0)
		}
		if !conf.Approved {
			text := rejectedText(conf)
			res := toolMessage(conv.ID, c, text, false, 0)
			res.ToolResult.Confirm = conf
			return res
		}
	}

	// 時間を測るのは実行だけ(確認を待った時間は入れない)
	start := time.Now()
	var text string
	var waited time.Duration
	if it, ok := t.(tool.Interactive); ok {
		// MCP のサーバーのツールは、実行の途中でサーバーが確認を求めてくることがある(0007 の 5-3)。
		// 時間の上限はツールが自分で数える(確認を待つ時間を数えないため)ので、execute は通さない
		var asked *Confirmation
		var allowedBy string
		text, err = it.RunInteractive(ctx, args, cs.askFor(ctx, conv, c, t, args, emit, &asked, &waited, &allowedBy))
		if asked != nil {
			conf = asked // カードに残すのは、サーバーからの確認の答え(差分を見て決めたほう)
		}
		if allowedBy != "" {
			cp.why = allowedBy
		}
	} else {
		text, err = cs.execute(ctx, t, args)
	}
	sec := (time.Since(start) - waited).Seconds()
	if err == nil && conf != nil && !conf.Approved {
		text += rememberNote(conf) // サーバーからの確認を「今後も同じ」で拒否した(上と同じ)
	}
	res := toolMessage(conv.ID, c, text, false, sec)
	if err != nil {
		res = toolMessage(conv.ID, c, errorPrefix+err.Error(), true, sec)
	}
	res.ToolResult.Confirm = conf
	if conf == nil && cp.policy != config.ToolOff && cp.why != "" {
		res.ToolResult.AllowedBy = cp.why // 聞かなかった理由をカードに出す(決定事項 9)
	}
	return res
}

// logUnasked は、ふだんは確認するツール(書き換えるツール・コマンド)を聞かずに実行することをログに出す(確認せずに実行したツールは Notice)。
// 実行の途中で確かめるツール(aibow の中の MCP のサーバー越しの run_command など)は、聞かずに受け入れたときに askFor が出すので、ここでは出さない
// (1回の実行で2行にしない)。
func (cs *Conversations) logUnasked(conv uuid.UUID, t tool.Tool, cp callPolicy, self bool) {
	_, confirmable := t.(tool.Confirmable)
	if self || (!confirmable && cp.why == "") {
		return
	}
	if cp.why == "" {
		log.Noticef("ツール %s は「確認しない」の扱いなので、聞かずに実行します(会話 %s)", t.Def().Name, conv)
		return
	}
	log.Noticef("ツール %s を聞かずに実行します(%s。会話 %s)", t.Def().Name, cp.why, conv)
}

// replyOffText は、「この返事の間は拒否」と答えたツールが、また呼ばれたときにモデルに返す結果(0051 の決定事項 11)。
// 同じツールを試し続けないように、使わずに答えるよう頼む
const replyOffText = "ユーザーはこのツールを使わないよう求めています。このツールを使わずに答えてください"

// rejectedText は、確認のカードで拒否したときにモデルに返す結果。
func rejectedText(conf *Confirmation) string {
	return tool.RejectedText(conf.Reason) + rememberNote(conf)
}

// rememberNote は、拒否を「今後も同じ」にしたときに結果に足す一言。この送信の間はツールがモデルに見えているので、呼び直さないように伝える。
//   - この会話の間(off):次の送信からはモデルに見せない
//   - この返事の間:この返事が終わるまで聞かずに断る(replyOffText)
func rememberNote(conf *Confirmation) string {
	switch {
	case conf.Remember != config.ToolOff:
		return ""
	case len(conf.Heads) > 0 && conf.ForReply:
		return "。" + headOffText(headsLabel(conf.Heads))
	case len(conf.Heads) > 0:
		return fmt.Sprintf("。この会話では、%s で始まるコマンドは今後使えません", headsLabel(conf.Heads))
	case conf.ForReply:
		return "。" + replyOffText
	default:
		return "。この会話では、このツールは今後使えません"
	}
}

// askFor は、MCP のサーバーが実行の途中で確認を求めてきたときに、ユーザーに聞く関数を作る(0007 の 5-3)。
//
// 聞くかどうかは、呼ぶ前の確認と同じく、ツールの扱いと呼び出しの中身で決める(callPolicyOf。会話の設定を読み直す。
// カードで「この会話では今後聞かない」にしたら、すぐ効く)。「確認しない」なら聞かずに受け入れる。聞いたときは、今の確認のカード
// (サーバーが送ってきた差分など)を出し、答えを asked に、待った時間を waited に入れる(結果に答えを残すためと、実行の秒数から待った時間を外すため)。
// 聞かずに受け入れた理由は allowedBy に入れる(カードに出す。0076)。
//
// 会話を読み直すときは、送信の ctx(sendCtx。利用者が入っている)を使う。確認を求める呼び出しの ctx は MCP のつながりのもので、利用者を持たないため。
func (cs *Conversations) askFor(sendCtx context.Context, conv Conversation, c format.ToolCall, t tool.Tool, args tool.Args, emit func(ChatEvent), asked **Confirmation, waited *time.Duration, allowedBy *string) tool.Ask {
	return func(ctx context.Context, pv tool.Preview) (tool.Answer, error) {
		set := conv.Settings
		if fresh, err := cs.loadOnly(sendCtx, conv.ID); err == nil {
			set = fresh.Settings
		}
		cp := cs.callPolicyOf(sendCtx, conv.ID, set, t, args)
		switch cp.policy {
		case config.ToolAllow:
			if cp.why == "" {
				log.Noticef("ツール %s: サーバーからの確認を、「確認しない」の扱いなので聞かずに受け入れます", t.Def().Name)
			} else {
				log.Noticef("ツール %s: サーバーからの確認を、聞かずに受け入れます(%s)", t.Def().Name, cp.why)
			}
			*allowedBy = cp.why
			return tool.Answer{Approved: true}, nil
		case config.ToolOff:
			// 呼ぶ前(runFound)に断っているので、ふつうは来ない(実行の途中で会話の設定が変わったとき)
			return tool.Answer{Approved: false, Reason: cp.why}, nil
		}
		begin := time.Now()
		got, err := cs.confirm(ctx, conv.ID, c, fixedPreview{Tool: t, pv: pv}, args, cp, emit)
		*waited += time.Since(begin)
		if err != nil {
			return tool.Answer{}, err
		}
		*asked = got
		return tool.Answer{Approved: got.Approved, Reason: got.Reason}, nil
	}
}

// fixedPreview は、確認の内容が先に決まっているもの(サーバーが送ってきた差分など)を、確認のカードに出すための入れ物。
type fixedPreview struct {
	tool.Tool
	pv tool.Preview
}

func (f fixedPreview) Preview(tool.Args) (tool.Preview, error) { return f.pv, nil }

// lookupTool は呼び出しを確かめて、実行するツールと引数を返す。
func (cs *Conversations) lookupTool(set ConversationSettings, c format.ToolCall) (tool.Tool, tool.Args, error) {
	if c.Error != "" {
		return nil, nil, errors.New(c.Error) // 書式が崩れていて読み取れなかった
	}
	tools := cs.toolsFor(set)
	t := tool.Find(tools, c.Name)
	if t == nil {
		return nil, nil, fmt.Errorf("ツール %s はありません%s(使えるツール: %s)", c.Name, didYouMean(tools, c.Name), tool.Names(tools))
	}
	args, err := tool.CheckArgs(t.Def(), c.Args)
	if err != nil {
		return nil, nil, err
	}
	return t, args, nil
}

// argsPreview は、確認の内容を作れないツール(読むだけのツール)を確認するときに、引数を見せる。
type argsPreview struct{ tool.Tool }

func (a argsPreview) Preview(args tool.Args) (tool.Preview, error) {
	b, err := json.MarshalIndent(args, "", "  ")
	if err != nil {
		return tool.Preview{}, err
	}
	return tool.Preview{Note: "確認", Args: string(b)}, nil
}

// didYouMean は、知らない名前で呼ばれたとき、MCP のツールのうち「__名前」で終わるものを「〜のことですか?」として返す。
//
// MCP のツールの名前にはサーバーの名前が前に付く(filesystem__list_directory)が、モデルは前の部分を落として書くことがある
// (名前空間を付ける前の会話の履歴をまねしたときなど)。勝手に読み替えず(取り違えが見えなくなるため)、正しい名前を教えて、モデルに呼び直させる。
func didYouMean(tools []tool.Tool, name string) string {
	var cands []string
	for _, t := range tools {
		if n := t.Def().Name; strings.HasSuffix(n, "__"+name) {
			cands = append(cands, n)
		}
	}
	if len(cands) == 0 {
		return ""
	}
	return "。" + strings.Join(cands, " か ") + " のことですか?"
}

// confirm は、実行してよいかをユーザーに確かめ、答えを待つ。
//
// 確認の内容(差分など)をツールに作らせ、confirm イベントで画面に送り、Confirm で答えが届くまで止まって待つ。
// 「ループを途中で止めて、ユーザーの返事を待つ」のは、チャネルで待つだけでできる。
// 待つ間は時間の上限に数えない(ユーザーが読む時間なので)。停止ボタン(ctx)では止まる。
// 確認の内容を作れないとき(置き換える場所が見つからない、など)は、聞かずにエラーを返す。
// cp は呼び出しの扱い(run_command なら、カードの「今後も同じ」が効く頭)。
func (cs *Conversations) confirm(ctx context.Context, conv uuid.UUID, c format.ToolCall, t tool.Confirmable, args tool.Args, cp callPolicy, emit func(ChatEvent)) (*Confirmation, error) {
	pv, err := t.Preview(args)
	if err != nil {
		return nil, err
	}
	req := ConfirmRequest{ID: uuid.NewV7().String(), Call: c, Preview: pv, ByHead: cp.byHead, Heads: cp.heads}
	p := &pendingConfirm{id: req.ID, tool: c.Name, req: req, byHead: cp.byHead, heads: cp.heads, answer: make(chan Confirmation, 1)}
	// 待っている確認は、この人の進行中の送信に置く(答えるとき・取り直すときも、自分の送信からしか引けない。turns.go)
	cs.turnMu.Lock()
	turn := cs.turnIn(ctx, conv)
	if turn != nil {
		turn.pending = p
	}
	cs.turnMu.Unlock()
	if turn == nil {
		// 送信の外からは確かめられない(答えを届ける先が無い)。聞かずに実行はしない
		return nil, errors.New("送信が終わっているため実行していません")
	}
	defer func() {
		cs.turnMu.Lock()
		if turn.pending == p {
			turn.pending = nil
		}
		cs.turnMu.Unlock()
	}()

	emit(ChatEvent{ConversationID: conv, Type: "confirm", Confirm: &req})
	select {
	case a := <-p.answer:
		return &a, nil
	case <-ctx.Done():
		return nil, errors.New("停止されたため実行していません")
	}
}

// Pending は、会話 conv で答えを待っている確認(待っていなければ nil)。
// 画面は confirm イベントでカードを出すが、ブラウザでは知らせ(SSE)が切れている間のイベントが届かない。
// つなぎ直したときにこれで取り直し、カードを出し直す(0024 の決定事項 15)。
// ほかの人の会話の確認は見せない(会話が ctx の利用者のものかを、保存先で確かめる)。
func (cs *Conversations) Pending(ctx context.Context, conv uuid.UUID) (*ConfirmRequest, error) {
	if _, err := cs.store.ConversationOnly(ctx, conv); err != nil {
		return nil, err
	}
	cs.turnMu.Lock()
	defer cs.turnMu.Unlock()
	if t := cs.turnIn(ctx, conv); t != nil && t.pending != nil {
		req := t.pending.req
		return &req, nil
	}
	return nil, nil
}

// Confirm は、確認を待っているツールに答える(画面の「実行する」「拒否」)。この1回だけの答え。
// 待っている確認が無い・ID が違う(停止した後に押した、など)ときはエラー。
func (cs *Conversations) Confirm(ctx context.Context, conv uuid.UUID, id string, approved bool, reason string) error {
	return cs.Answer(ctx, conv, id, Confirmation{Approved: approved, Reason: reason})
}

// Answer は、確認を待っているツールに答える。a.Remember があれば、そのツールのこの会話でのこれから先の扱いにする(0010)。
// 扱いは答えを渡す前に保存する(返ったときには保存済みなので、画面はすぐ会話の設定を読み直せる)。保存できなければ答えずにエラーを返す。
// a.ForReply なら会話の設定には書かず、この返事(進行中の送信)の間だけ覚える(0051 の決定事項 12)。
func (cs *Conversations) Answer(ctx context.Context, conv uuid.UUID, id string, a Confirmation) error {
	if a.Remember != "" && !a.Remember.ValidInConversation() {
		return fmt.Errorf("これから先の扱い %q は知らない値です", a.Remember)
	}
	if a.ForReply && a.Remember != config.ToolAllow && a.Remember != config.ToolOff {
		return fmt.Errorf("この返事の間の扱い %q は知らない値です(allow か off)", a.Remember)
	}
	// 自分の進行中の送信が待っている確認だけに答えられる(ほかの人の確認は、ID を知っていても引けない。turns.go)。
	// answerMu は、答える処理(扱いの保存 → 答えを渡す)を1つずつにする。turnMu を持ったまま保存先を呼ばないため、ロックを分けている
	// (保存先が HTTP の向こうにあると、その間ほかの人の送信の始まりまで待たせてしまう)
	cs.answerMu.Lock()
	defer cs.answerMu.Unlock()
	waiting := func() *pendingConfirm {
		cs.turnMu.Lock()
		defer cs.turnMu.Unlock()
		if t := cs.turnIn(ctx, conv); t != nil && t.pending != nil && t.pending.id == id {
			return t.pending
		}
		return nil
	}
	p := waiting()
	if p == nil {
		return errors.New("この確認はもう待っていません(停止したか、すでに答えています)")
	}
	if p.byHead {
		// run_command は、ツールではなくコマンドの頭に効かせる(0076 の決定事項 6)
		return cs.answerByHead(ctx, conv, p, a)
	}
	if a.Remember != "" && !a.ForReply {
		if err := cs.SetToolPolicy(ctx, conv, p.tool, a.Remember); err != nil {
			return fmt.Errorf("ツール %s のこれから先の扱いを保存できません: %w", p.tool, err)
		}
		log.Noticef("ツール %s のこの会話での扱いを %s にしました(確認のカードから)", p.tool, a.Remember)
	}
	// 2回押しても、答えは1回だけ届ける(保存している間に停止されていたら、もう待っていない)
	cs.turnMu.Lock()
	t := cs.turnIn(ctx, conv)
	still := t != nil && t.pending == p
	if still {
		t.pending = nil
		if a.ForReply {
			if t.forReply == nil {
				t.forReply = map[string]config.ToolPolicy{}
			}
			t.forReply[p.tool] = a.Remember
		}
	}
	cs.turnMu.Unlock()
	if still && a.ForReply {
		log.Noticef("ツール %s をこの返事の間は %s にしました(確認のカードから。会話の設定には保存しません)", p.tool, a.Remember)
	}
	if !still {
		return errors.New("この確認はもう待っていません(停止したか、すでに答えています)")
	}
	a.Reason = strings.TrimSpace(a.Reason)
	p.answer <- a
	return nil
}

// answerByHead は、run_command の確認に答える。「今後も同じ」は、まだ許していない頭 p.heads に効かせる(つないだコマンドの全体は覚えない)。
// この会話の間なら会話の設定のコマンドの許可(CommandRules)に、この返事の間なら進行中の送信に書く。answerMu を持って呼ぶ。
func (cs *Conversations) answerByHead(ctx context.Context, conv uuid.UUID, p *pendingConfirm, a Confirmation) error {
	if a.Remember != "" && len(p.heads) == 0 {
		// 区切れないコマンド・頭がもう全部許されているコマンドは、覚える頭が無い(カードでも選べない)。この1回だけの答えにする
		log.Infof("コマンドの頭が無いので、「今後も同じ答えにする」はこの1回だけにします(会話 %s)", conv)
		a.Remember, a.ForReply = "", false
	}
	if a.Remember != "" {
		a.Heads = slices.Clone(p.heads)
	}
	if a.Remember != "" && !a.ForReply {
		if err := cs.SetCommandRules(ctx, conv, a.Heads, a.Remember); err != nil {
			return fmt.Errorf("コマンド %s のこれから先の扱いを保存できません: %w", headsLabel(a.Heads), err)
		}
		log.Noticef("%s で始まるコマンドを、この会話では%sにしました(確認のカードから)", headsLabel(a.Heads), headPolicyLabel(a.Remember))
	}
	cs.turnMu.Lock()
	t := cs.turnIn(ctx, conv)
	still := t != nil && t.pending == p
	if still {
		t.pending = nil
		if a.Remember != "" && a.ForReply {
			if t.replyRules == nil {
				t.replyRules = map[string]config.ToolPolicy{}
			}
			for _, h := range a.Heads {
				t.replyRules[tool.CommandRule(h)] = a.Remember
			}
		}
	}
	cs.turnMu.Unlock()
	if !still {
		return errors.New("この確認はもう待っていません(停止したか、すでに答えています)")
	}
	if a.Remember != "" && a.ForReply {
		log.Noticef("%s で始まるコマンドを、この返事の間は%sにしました(確認のカードから。会話の設定には保存しません)", headsLabel(a.Heads), headPolicyLabel(a.Remember))
	}
	a.Reason = strings.TrimSpace(a.Reason)
	p.answer <- a
	return nil
}

// headPolicyLabel は、コマンドの頭の扱いをログに書く言葉。
func headPolicyLabel(p config.ToolPolicy) string {
	if p == config.ToolOff {
		return "使わない"
	}
	return "確認せずに実行する"
}

// SetToolPolicy は、会話のツールの扱いの上書きを1つだけ変えて保存する(policy が空なら上書きを消す)。
// 会話の設定を丸ごと書き戻さないので、画面が持っている設定と関係なく、すぐ効く(確認のカードから使う。0010)。
func (cs *Conversations) SetToolPolicy(ctx context.Context, id uuid.UUID, name string, policy config.ToolPolicy) error {
	if policy != "" && !policy.ValidInConversation() {
		return fmt.Errorf("ツール %s の扱い %q は知らない値です", name, policy)
	}
	c, err := cs.store.ConversationOnly(ctx, id)
	if err != nil {
		return err
	}
	// プロファイルで使えないツールは、会話の上書きを書けない(確認のカードの「この会話では今後聞かない」なども)
	p, err := cs.profileFor(ctx, c.ProfileID)
	if err != nil {
		return err
	}
	if g, ok := cs.groupOfTool(name); policy != "" && p != nil && (slices.Contains(p.Rules.Off.Tools, name) || ok && p.Rules.offGroup(g)) {
		return errOff(p, "ツール "+name)
	}
	set := c.Settings.normalized()
	set.ToolPolicies = maps.Clone(set.ToolPolicies)
	if policy == "" {
		delete(set.ToolPolicies, name)
	} else {
		if set.ToolPolicies == nil {
			set.ToolPolicies = map[string]config.ToolPolicy{}
		}
		set.ToolPolicies[name] = policy
	}
	c.Settings = set
	return cs.store.UpdateConversation(ctx, c)
}

// execute はツールを実行する。時間の上限を付け、ツールが ctx を見ずに止まらなくても、待つのは上限まで。
func (cs *Conversations) execute(ctx context.Context, t tool.Tool, args tool.Args) (string, error) {
	limit, grace := toolTimeout, time.Duration(0)
	if l, ok := t.(tool.TimeLimiter); ok {
		// 上限を自分で決めるツールは、ctx が止まったら後片付けをして返ってくる約束(run_command は子プロセスを止めてから、ここまでの出力を返す)。
		// その結果を受け取れるよう、少し待つ。ほかのツールは今までどおり、上限で待つのをやめる
		limit, grace = l.TimeLimit(), stopGrace
	}
	tctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	type result struct {
		text string
		err  error
	}
	done := make(chan result, 1)
	go func() {
		text, err := t.Run(tctx, args)
		done <- result{text, err}
	}()
	select {
	case r := <-done:
		return r.text, r.err
	case <-tctx.Done():
		if grace > 0 {
			select {
			case r := <-done:
				return r.text, r.err
			case <-time.After(grace):
			}
		}
		if ctx.Err() != nil {
			return "", errors.New("停止されました")
		}
		return "", fmt.Errorf("時間の上限(%d 秒)を超えたため止めました", int(limit.Seconds()))
	}
}

// fitResult は、結果を足すと今の組が会話の上限を超えるとき、入る長さで結果を切り、どこで切ったかと続きの取り方を添える(0025 の決定事項 4)。
//
// 結果をそのまま保存すると、次の生成の前の checkFits で止まり、会話は上限を超えたまま残ってしまう
// (最新の組は要約しないので、次の質問を送るまで「今すぐ要約」もできない)。
// 以前は結果を捨てて「範囲を絞って呼び直して」とだけ返していたが、小さいモデルはどう変えればよいか決められず、
// 同じ呼び出しを繰り返した(2026-10-25。_docs/tuning.md の「仕様の相談を試す」)。渡せる分を渡し、続きは具体的な数で伝える。
// 1行も入らないほど残りが無ければ、今までどおり渡さずにエラーの結果にし、full を true で返す(呼ぶ側は、次の生成でツールを見せない)。
func (cs *Conversations) fitResult(set ConversationSettings, history []StoredMessage, res StoredMessage) (fitted StoredMessage, full bool, err error) {
	limit := cs.limitsOf(set).history
	with, err := cs.turnTokens(set, append(slices.Clip(history), res))
	if err != nil || with <= limit {
		return res, false, err
	}
	without, err := cs.turnTokens(set, history)
	if err != nil {
		return res, false, err
	}
	// 残りを全部使うと、モデルが次に書く呼び出しや答えが入らない(次の回の checkFits で止まる)。残りの 3/4 までにして、1/4 を空けておく
	cut, ok, err := cs.cutToFit(set, history, res, without+(limit-without)*3/4, with, without)
	if err != nil {
		return res, false, err
	}
	name := res.ToolResult.Call.Name
	if ok {
		log.Infof("ツール %s の結果が会話の上限に入らないので、切って渡します(結果は約 %d トークン、残りは約 %d トークン。渡すのは %d 文字のうち %d 文字)",
			name, with-without, limit-without, utf8.RuneCountInString(res.Content), utf8.RuneCountInString(cut.Content))
		return cut, false, nil
	}
	log.Infof("ツール %s の結果が会話の上限に入らず、残りが少ないので渡しません(結果は約 %d トークン、残りは約 %d トークン)", name, with-without, max(0, limit-without))
	res.Content = fmt.Sprintf("%s結果が長すぎて会話の上限に入らないため、渡せません(結果は約 %d トークン、会話の上限の残りは約 %d トークンしかありません)。"+
		"これ以上ツールの結果を読めないので、ここまでに分かったことで答えてください",
		errorPrefix, with-without, max(0, limit-without))
	res.ToolResult.Error = true
	return res, true, nil
}

// cutToFit は、結果の先頭から、今の組が target トークンに収まる長さだけを残し、切ったことと続きの取り方を書き添える。
// 行の切れ目で切る(read_file の結果は行番号の付いた行なので、続きを offset で言える)。何も残らなければ ok が false。
//
// 長さは、数えながら探す(数えるのは毎回、モデルに渡すのと同じ形の文字列。トークンと文字数の比は文の種類で違うため)。
// with・without は、結果をそのまま足したときと、結果なしのときの今の組のトークン数(fitResult が数えたもの)。
// トークン数は文字数にほぼ比例するので、その比で当たりを付けてから、その近くを探す(0069 の決定事項 9)。
// 1〜全文字を二分探索すると十数回数えるが、当たりの近くから探せば数回で済む。決まる長さは、どちらで探しても同じ
// (「入る一番長い形」。トークン数が文字数とともに増える限り)。
func (cs *Conversations) cutToFit(set ConversationSettings, history []StoredMessage, res StoredMessage, target, with, without int) (StoredMessage, bool, error) {
	runes := []rune(res.Content)
	cut := func(keep int) StoredMessage {
		c := res
		c.Content = cutResult(res.ToolResult.Call.Name, runes, keep)
		return c
	}
	tokens := func(c StoredMessage) (int, error) {
		return cs.turnTokens(set, append(slices.Clip(history), c))
	}
	// fits は、先頭 keep 文字を残した形が target に収まるか。1行も残らない形は短すぎるので、もっと長いほうを探す
	fits := func(keep int) (bool, error) {
		c := cut(keep)
		if c.Content == "" {
			return true, nil
		}
		n, err := tokens(c)
		return n <= target, err
	}

	// 当たりを付ける:比で決めたところを1回数え、外れた分を同じ比で直す
	// (切った形には「ここで切りました」の文が付くので、比だけの当たりはその分ずれる)
	guess := guessKeep(len(runes), target, with, without)
	if c := cut(min(max(guess, 1), len(runes)-1)); c.Content != "" && with > without {
		n, err := tokens(c)
		if err != nil {
			return res, false, err
		}
		guess += int(int64(target-n) * int64(len(runes)) / int64(with-without))
	}
	keep, err := searchLongest(1, len(runes)-1, guess, max(1, len(runes)/512), fits)
	if err != nil {
		return res, false, err
	}
	if keep < 1 {
		return StoredMessage{}, false, nil
	}
	best := cut(keep)
	if best.Content == "" {
		return StoredMessage{}, false, nil
	}
	return best, true, nil
}

// guessKeep は、結果の先頭を何文字残せば target に収まりそうかの当たり。
// 結果の1文字あたりのトークン数 ≒ (with − without) ÷ 結果の文字数、として、残りの target − without を割る。
func guessKeep(runes, target, with, without int) int {
	if with <= without {
		return runes / 2 // 比が分からない(結果が1トークンも増やさない)ときは真ん中から
	}
	return int(int64(runes) * int64(target-without) / int64(with-without))
}

// searchLongest は、lo〜hi のうち ok が true になる一番大きい値を返す(無ければ lo − 1)。
// ok は、小さい値で true、ある所から先は false、という形であること(二分探索の前提)。
//
// guess から始め、true なら上へ、false なら下へ、step から幅を倍にしながら広げて、true と false の境目を挟む(指数探索)。
// 挟んだら、その間を二分探索する。当たりが近く step が小さいほど、数える回数が少なくて済む(外れても、幅を倍にするので遠くまで届く)。
func searchLongest(lo, hi, guess, step int, ok func(int) (bool, error)) (int, error) {
	if lo > hi {
		return lo - 1, nil
	}
	guess = min(max(guess, lo), hi)
	yes, no := lo-1, hi+1 // yes: true と分かっている一番大きい値、no: false と分かっている一番小さい値
	step = max(step, 1)
	r, err := ok(guess)
	if err != nil {
		return 0, err
	}
	if r {
		for yes = guess; yes < hi; step *= 2 {
			next := min(yes+step, hi)
			if r, err = ok(next); err != nil {
				return 0, err
			}
			if !r {
				no = next
				break
			}
			yes = next
		}
	} else {
		for no = guess; no > lo; step *= 2 {
			next := max(no-step, lo)
			if r, err = ok(next); err != nil {
				return 0, err
			}
			if r {
				yes = next
				break
			}
			no = next
		}
	}
	for no-yes > 1 {
		mid := yes + (no-yes)/2
		if r, err = ok(mid); err != nil {
			return 0, err
		}
		if r {
			yes = mid
		} else {
			no = mid
		}
	}
	return yes, nil
}

// readLine は、read_file の結果の行の頭(行番号とタブ)。
var readLine = regexp.MustCompile(`(?m)^(\d+)\t`)

// cutResult は、結果の先頭 keep 文字を行の切れ目まで戻して残し、切ったことと続きの取り方を書き添える。
// 1行目の途中でしか切れない(改行が無い長い結果)なら、そこで切る。read_file の結果は行の途中では切らない(続きを offset で言えないため)。
// 1行も残らないなら空。
func cutResult(tool string, runes []rune, keep int) string {
	text := string(runes[:keep])
	i := strings.LastIndexByte(text, '\n')
	if i >= 0 {
		text = text[:i]
	}
	if tool == "read_file" {
		m := readLine.FindAllStringSubmatch(text, -1)
		if i < 0 || len(m) == 0 {
			return ""
		}
		last := m[len(m)-1][1]
		n, _ := strconv.Atoi(last)
		return fmt.Sprintf("%s\n(会話の上限に入らないため、%d 行目までで切りました。続きは offset=%d で読めます)", text, n, n+1)
	}
	return fmt.Sprintf("%s\n(会話の上限に入らないため、ここで切りました。渡したのは結果の約 %d%% です。続きが要るときは、範囲を絞って呼び直してください)",
		text, len([]rune(text))*100/len(runes))
}

// answerNow は、次の生成でツールを見せず、ここまでに分かったことで答えさせる理由。
// どれも「ツールを外し、最後に頼みを足す。それでも呼んだら止める」の同じ手当てで、違うのは頼みと止めたときの文だけ
type answerNow int

const (
	keepGoing     answerNow = iota // 普段どおり(ツールを見せる)
	noRoomLeft                     // 会話の上限の残りが無く、ツールの結果を渡せなかった(0025 の決定事項 11)
	repeatedCalls                  // 同じ呼び出しが続いた(0028)
)

// note は、ツールを見せない生成の最後に足す頼み。call は続けて呼ばれたツールの名前。
func (a answerNow) note(call string) string {
	if a == repeatedCalls {
		return fmt.Sprintf(repeatedNote, call)
	}
	return noRoomNote
}

// reason は、ログに出す理由。
func (a answerNow) reason(call string) string {
	if a == repeatedCalls {
		return fmt.Sprintf("ツール %s が同じ引数で続けて呼ばれたので", call)
	}
	return "会話の上限の残りが無いので"
}

// refused は、ツールを見せずに頼んだのにモデルがツールを呼んだときに、止める理由と対処。
func (a answerNow) refused(call string) error {
	if a == repeatedCalls {
		return fmt.Errorf("ツール %s を同じ引数で続けて呼んだので、ツールを使わずに答えるよう頼みましたが、モデルがまたツールを呼んだため止めました。"+
			"何を答えてほしいかをはっきり書いて頼み直すか、ツールの扱いが得意なモデルで試してください", call)
	}
	return errors.New("会話の上限の残りが無いので、ツールを使わずに答えるよう頼みましたが、モデルがツールを呼んだため止めました。" +
		"会話の上限を上げるか、読む範囲やファイルを指定して頼み直してください")
}

// repeatedNote は、同じ呼び出しが続いたあとの生成で、最後に足す頼み(0028 の決定事項 4)。%[1]s はツールの名前。
// 結果はもう渡してあることをはっきり書く(小さいモデルは、結果を読まずに呼び直していることが多いため)
const repeatedNote = "(aibow からのお知らせ)ツール %[1]s を同じ引数で続けて呼びました。その結果はもう上にあり、これ以上ツールは使えません。" +
	"ここまでのツールの結果を使って、頼まれたことに答えてください。\n" +
	"(Note from aibow) You called %[1]s again with the same arguments. Its result is already above, and you cannot call tools any more. " +
	"Answer using the tool results so far."

// noRoomNote は、会話の上限の残りが無くなったあとの生成で、最後に足す頼み(0025 の決定事項 12)。
// 返事を書くのはモデルなので、何語で頼まれたかに合わせられるよう、短い日本語と英語の両方で書く
const noRoomNote = "(aibow からのお知らせ)会話の上限に達したので、これ以上ファイルを読めず、ツールも使えません。" +
	"ここまでに読んだ内容だけで、頼まれたことに答えてください。読めなかったファイルがあれば、その名前を添えてください。\n" +
	"(Note from aibow) The conversation limit has been reached. You cannot read more files or call tools. Answer with what you have read so far."

// repeatedFailure は、同じ呼び出しが同じエラーで続いたかを見る(0025 の決定事項 6)。
// 小さいモデルは、エラーの結果を読んでも呼び出しを変えずに繰り返すことがある。maxToolCalls(20 回)まで待たずに止め、理由と対処を出す。
type repeatedFailure struct {
	last   string // 直前のエラーの呼び出しと結果(エラーでなければ空)
	twice  bool
	call   string
	result string
}

func (f *repeatedFailure) note(c format.ToolCall, res StoredMessage) {
	if !res.ToolResult.Error {
		f.last = ""
		return
	}
	key := fmt.Sprintf("%s %v\x00%s", c.Name, c.Args, res.Content)
	if key == f.last {
		f.twice, f.call, f.result = true, c.Name, res.Content
	}
	f.last = key
}

// stop は、同じ呼び出しが同じエラーで2回続いていたら、止める理由のエラーを返す。
func (f *repeatedFailure) stop() error {
	if !f.twice {
		return nil
	}
	return fmt.Errorf("ツール %s を同じ引数で呼び、同じエラーが2回続いたため、止めました(%s)。"+
		"会話の上限を上げるか、読む範囲やファイルを指定して頼み直してください", f.call, firstLine(strings.TrimPrefix(f.result, errorPrefix)))
}

// repeatedCall は、同じ呼び出し(名前と引数)が続けて呼ばれたかを見る(0028)。
// 小さいモデル(llama3.2:3b など)は、成功した結果を渡しても答えずに同じ呼び出しを繰り返すことがある。
// 結果は比べない(get_current_time の結果は秒が変わるので、結果まで比べると見つけられない)。
// 続けて、だけを見るのは、「直す → テストを動かす → 直す → テストを動かす」のような、間に別の呼び出しを挟む正しい繰り返しを止めないため
type repeatedCall struct {
	last  string // 直前の呼び出し(読み取れなかった呼び出しのあとは空)
	twice bool
	call  string // 続けて呼ばれたツールの名前
}

func (r *repeatedCall) note(c format.ToolCall) {
	if c.Error != "" { // 書式の崩れは「別の呼び出し」として数え直す(0028 の決定事項 8)
		r.last = ""
		return
	}
	key := fmt.Sprintf("%s %v", c.Name, c.Args)
	if key == r.last && !r.twice {
		r.twice, r.call = true, c.Name
	}
	r.last = key
}

// toolMessage はツールの結果の発言を作る。
func toolMessage(conv uuid.UUID, c format.ToolCall, text string, isErr bool, sec float64) StoredMessage {
	return StoredMessage{
		ID: uuid.NewV7(), ConversationID: conv, Role: "tool", Content: text,
		ToolResult: &ToolResult{Call: c, Error: isErr, Sec: sec},
		CreatedAt:  time.Now(),
	}
}
