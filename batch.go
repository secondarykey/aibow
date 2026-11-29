package aibow

import (
	"strings"
	"time"
)

// textBatchInterval は、生成中の断片(思考・答え・要約)をまとめて画面に送る間隔(0068)。
// 1トークンごとに送ると、そのたびに JSON にして Wails の IPC / SSE を通り、画面を描き直す。
// まとめて送ると、知らせの回数が数分の1になる(人の目には 50 ミリ秒ごとでも滑らかに見える)。
const textBatchInterval = 50 * time.Millisecond

// textBatcher は、生成中の断片を溜めて、前に送ってから interval がたっていたらまとめて送る。
//
// タイマーの goroutine は使わない:断片が届いたときにだけ時間を見る。
// そのため、最後に溜まった分は Flush で必ず送る(生成が終わったとき・種類が切り替わるとき)。
// 最初の断片は「前に送ってから時間がたっている」扱いなので、すぐ送られる(最初の文字が遅れない)。
//
// 同じ goroutine から呼ぶ前提(engine の onThinking / onContent は生成の goroutine から順に呼ばれる)。
type textBatcher struct {
	interval time.Duration
	send     func(kind, text string) // まとめた断片を送る(kind は "thinking" / "content" / "summary")
	now      func() time.Time        // テストで時刻を差し替える

	kind string          // 溜めている断片の種類
	buf  strings.Builder // 溜めている断片
	last time.Time       // 前に送った時刻(ゼロなら、まだ送っていない)

	pieces int // 受け取った断片の数(学習用のログ)
	sent   int // 送った回数(学習用のログ)
}

func newTextBatcher(interval time.Duration, send func(kind, text string)) *textBatcher {
	return &textBatcher{interval: interval, send: send, now: time.Now}
}

// Add は断片を1つ受け取る。種類が変わったら(thinking → content)、先に溜めた分を送って順番を崩さない。
func (b *textBatcher) Add(kind, text string) {
	b.pieces++
	if b.buf.Len() > 0 && kind != b.kind {
		b.Flush()
	}
	b.kind = kind
	b.buf.WriteString(text)
	if now := b.now(); b.last.IsZero() || now.Sub(b.last) >= b.interval {
		b.flushAt(now)
	}
}

// Flush は溜めた分があれば送る。生成が終わったとき(Generate が返ったとき)に必ず呼ぶ。
func (b *textBatcher) Flush() {
	if b.buf.Len() == 0 {
		return
	}
	b.flushAt(b.now())
}

func (b *textBatcher) flushAt(now time.Time) {
	if b.buf.Len() == 0 {
		return
	}
	text := b.buf.String()
	b.buf.Reset()
	b.last = now
	b.sent++
	b.send(b.kind, text)
}
