package aibow

// count_cache.go: トークン数を数えた回数と時間(0069)。
//
// 会話の上限に収まっているかは、送信のたびに何度も確かめる(compact.go の checkFits・prepare、agent.go の elideOld・fitResult)。
// 確かめるたびに、会話全体に書式を当てて最初からトークンにし直すので、1回の送信で同じ内容を何度も数えている。
// どれだけ数えているかを、送信ごとに Info のログに出す(学習用)。

import (
	"sync/atomic"
	"time"
	"uuid"

	"github.com/secondarykey/aibow/format"
	"github.com/secondarykey/aibow/log"
)

// tokenCounts は、数えた回数と時間の合計(起動してから)。いくつもの会話の送信とメーターが同時に数えるので atomic にする。
type tokenCounts struct {
	calls atomic.Int64 // 数えた回数
	hits  atomic.Int64 // そのうち、覚えていた値を使った回数
	nanos atomic.Int64 // 数えるのにかかった時間(ナノ秒)
}

// countStats は、ある時点の tokenCounts の写し(送信の始めと終わりの差を出すため)。
type countStats struct {
	calls, hits int64
	took        time.Duration
}

func (c *tokenCounts) snapshot() countStats {
	return countStats{calls: c.calls.Load(), hits: c.hits.Load(), took: time.Duration(c.nanos.Load())}
}

// count は、p のトークン数を gen で数え、回数と時間を足す。
func (c *tokenCounts) count(gen Generator, p format.Prompt) (int, error) {
	start := time.Now()
	n, err := gen.CountTokens(p)
	c.calls.Add(1)
	c.nanos.Add(int64(time.Since(start)))
	return n, err
}

// logCountsSince は、start から今までに数えた回数と時間を、会話 id の送信の記録としてログに出す(学習用。0069 の決定事項 11)。
// 回数は Conversations 全体のものなので、ほかの会話の送信(0023 の並列)やメーターが同時に数えた分も入る(学習用なので厳密でなくてよい)。
func (cs *Conversations) logCountsSince(id uuid.UUID, start countStats) {
	now := cs.counts.snapshot()
	calls, hits, took := now.calls-start.calls, now.hits-start.hits, now.took-start.took
	if calls == 0 {
		return
	}
	log.Infof("会話 %s: トークンを数えた %d 回(うち覚えていた値を使った %d 回)、数えるのにかかった時間 %.2f 秒", id, calls, hits, took.Seconds())
}
