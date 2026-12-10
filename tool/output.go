package tool

// output.go: ツールの実行中の出力を、呼んだ側へ少しずつ渡す仕組み(0077)。
//
// run_command は、終わってから結果をまとめて返す。時間のかかるコマンド(go test など)では、何をしているかが終わるまで分からないので、
// 実行中の出力を「書き先」に渡して画面に流す。書き先は ctx で運ぶ:
//
//	会話の仕組み(runTool)── ctx に書き先を入れる ──→ ツール(run_command)── 出力を渡す ──→ 書き先(tool_output のイベント)
//	MCP のサーバー(mcp/server)── progressToken があれば、書き先を入れる ──→ ツール ──→ 書き先(notifications/progress)
//
// ctx で運ぶのは、Tool の形(Run(ctx, args))を変えずに済み、tool パッケージが MCP や会話の仕組みを知らないままでいられるため。
// 途中の出力は見せるだけで、モデルに渡す結果(Run の戻り値)は今までどおり。書き先が無ければ何もしない。

import (
	"context"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

type outputKey struct{}

// WithOutput は、ツールの実行中の出力の書き先 w を入れた ctx を返す。
// w は同じ呼び出しの中で何回も呼ばれる(同時には呼ばれない)。渡すのは、前の回のあとに増えた分の文。
func WithOutput(ctx context.Context, w func(text string)) context.Context {
	return context.WithValue(ctx, outputKey{}, w)
}

// OutputOf は、ctx の出力の書き先(WithOutput で入れたもの)。無ければ nil。
func OutputOf(ctx context.Context) func(text string) {
	w, _ := ctx.Value(outputKey{}).(func(string))
	return w
}

const (
	// liveInterval は、途中の出力を書き先に渡す間隔の短いほう。
	// 行ごとに渡すと go test -v のような出力の多いコマンドで、MCP の通知と画面のイベントがあふれるため、ためてまとめて渡す
	liveInterval = 500 * time.Millisecond
	// liveMax は、1回に渡す出力の上限のバイト数。超えたら前を捨てて末尾を渡す(画面は最後の 10 行ほどしか出さないため)
	liveMax = 4096
)

// liveOutput は、コマンドの出力をためて、間隔ごとに書き先に渡す。
type liveOutput struct {
	w        func(string)
	interval time.Duration

	mu      sync.Mutex
	pending []byte // まだ渡していない出力(前の回に残した、途中で切れた文字も)

	stop chan struct{}
	done chan struct{}
}

// newLiveOutput は、書き先 w に出力を渡す係を作り、間隔ごとに渡し始める。w が nil なら nil(何もしない)。
func newLiveOutput(w func(string), interval time.Duration) *liveOutput {
	if w == nil {
		return nil
	}
	l := &liveOutput{w: w, interval: interval, stop: make(chan struct{}), done: make(chan struct{})}
	go l.loop()
	return l
}

func (l *liveOutput) loop() {
	defer close(l.done)
	tick := time.NewTicker(l.interval)
	defer tick.Stop()
	for {
		select {
		case <-tick.C:
			if s := l.take(); s != "" {
				l.w(s)
			}
		case <-l.stop:
			return
		}
	}
}

// add は、コマンドが書いた出力を足す。ためるのは最後の liveMax バイトほどまで(どうせ前は捨てるので、全部はためない)。
func (l *liveOutput) add(p []byte) {
	if l == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.pending = append(l.pending, p...)
	if len(l.pending) > 2*liveMax {
		// 残すのは liveMax より少し多く(次の回に回す末尾の分)。take が必ず liveMax で切り直し、そのときに先頭の途中の文字も落とす
		l.pending = append(l.pending[:0], l.pending[len(l.pending)-liveMax-2*utf8.UTFMax:]...)
	}
}

// close は、渡すのをやめる。残りは渡さない(すぐあとに結果が届くため)。戻ったあとは、もう書き先を呼ばない。
func (l *liveOutput) close() {
	if l == nil {
		return
	}
	close(l.stop)
	<-l.done
}

// take は、ためた出力を、渡せる文にして取り出す。
//
//   - 末尾の途中で切れた文字(日本語は3バイト)と、CRLF の途中かもしれない末尾の CR は、次の回に回す
//   - liveMax を超えたら前を捨てる(切った先頭の途中の文字も落とす)
//   - CRLF は LF にし、UTF-8 でないバイトは置き換える(モデルに渡す結果と同じ扱い)。単独の CR はそのまま(読む側が「行を描き直す」と読む)
func (l *liveOutput) take() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	ready, rest := splitIncomplete(l.pending)
	l.pending = append([]byte(nil), rest...)
	if len(ready) > liveMax {
		ready = []byte(trimRuneStart(ready[len(ready)-liveMax:]))
	}
	if len(ready) == 0 {
		return ""
	}
	s := strings.ReplaceAll(string(ready), "\r\n", "\n")
	return strings.ToValidUTF8(s, "?")
}

// splitIncomplete は、b を「今渡せる分」と「次の回に回す末尾」に分ける。
// 回すのは、途中で切れた UTF-8 の文字と、末尾の CR(次に LF が来れば CRLF なので、分けて渡すと CR だけが届いてしまう)。
func splitIncomplete(b []byte) (ready, rest []byte) {
	n := len(b)
	if n > 0 && b[n-1] == '\r' {
		return b[:n-1], b[n-1:]
	}
	for i := n - 1; i >= 0 && i >= n-utf8.UTFMax; i-- {
		if !utf8.RuneStart(b[i]) {
			continue
		}
		if !utf8.FullRune(b[i:]) {
			return b[:i], b[i:]
		}
		break
	}
	return b, nil
}
