package aibow

// count_cache.go: 数えたトークン数を覚えておく(メモ化。0069)。
//
// 会話の上限に収まっているかは、送信のたびに何度も確かめる(compact.go の checkFits・prepare、agent.go の elideOld・fitResult)。
// 確かめるたびに、会話全体に書式を当てて最初からトークンにし直すので、1回の送信で同じ内容を何度も数えていた。
// 呼ぶ側の流れ(確かめる所ごとに数える)は読みやすいので変えず、ここで「同じ入力なら同じ答え」を覚えておくことで重なりを消す。
//
// 同じ入力とみなすもの(キー)は「モデル + 書式を当てる前の内容(format.Prompt)」。
// モデルが変わると同じ文章でもトークン数が変わる(語彙と書式が違う)ので、モデルもキーに入れる。
// キーを間違えると、違う内容に前の答えを返してしまう(会話の上限の判断がずれる)。欄を足したら promptKey も直す(テストが知らせる)。
//
// 覚えるのはメモリの中だけ(アプリを閉じれば消える)。トークン数を保存しない方針はそのまま。
// 数えた回数と時間は、送信ごとに Info のログに出す(学習用)。

import (
	"container/list"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"hash"
	"io"
	"sync"
	"sync/atomic"
	"time"
	"uuid"

	"github.com/secondarykey/aibow/format"
	"github.com/secondarykey/aibow/log"
)

// tokenCacheSize は覚えておく数(最近使ったもの。0069 の決定事項 4)。
// 1件はハッシュ 32 バイト + 数なので、全部で十数 KB。結果を切る長さの二分探索の候補で、会話を開くときに使う値が押し出されない大きさ
const tokenCacheSize = 256

type cacheKey [sha256.Size]byte

// tokenCounter は、数えた結果を覚えておく係と、数えた回数・時間の合計(起動してから)。
// いくつもの会話の送信(0023 の並列)とメーターが同時に数えるので、覚えた値は mu で、回数と時間は atomic で守る。
type tokenCounter struct {
	mu      sync.Mutex
	model   string                     // 覚えている値を数えたモデル(ID と書式の名前)。変わったら全部捨てる
	entries map[cacheKey]*list.Element // キー → order の要素
	order   list.List                  // 前ほど最近使った。要素の値は *cacheEntry

	calls atomic.Int64 // 数えた回数(覚えていた値を使った回も入れる)
	hits  atomic.Int64 // そのうち、覚えていた値を使った回数
	nanos atomic.Int64 // 数えるのにかかった時間(ナノ秒。覚えていた値を使った回は、キーを作った時間だけ)
}

type cacheEntry struct {
	key    cacheKey
	tokens int
}

// count は、p のトークン数を返す。前に同じモデルで同じ内容を数えていれば、覚えていた値を返し、gen には聞かない。
func (c *tokenCounter) count(gen Generator, p format.Prompt) (int, error) {
	start := time.Now()
	info := gen.Info()
	if info == nil {
		// モデルが無い(ErrNoModel)・サーバーがモデルを入れ替えている途中:覚えずに、今までどおり数える(エラーもそのまま返す)
		n, err := gen.CountTokens(p)
		c.record(start, false)
		return n, err
	}
	model := info.ID + "\x00" + info.Format
	key := promptKey(model, p)
	if n, ok := c.lookup(model, key); ok {
		c.record(start, true)
		return n, nil
	}
	// 数えている間はロックを持たない(サーバーモードでは HTTP の往復を待つので、ほかの会話を止めないため)。
	// 同じものを同時に2回数えることがあっても、答えは同じなので構わない
	n, err := gen.CountTokens(p)
	c.record(start, false)
	if err != nil {
		return n, err // 数えられなかったものは覚えない(モデルを読み込めば数えられるようになる)
	}
	// 数えている間にモデルが入れ替わったら、どちらのモデルで数えた値か分からないので覚えない
	if after := gen.Info(); after != nil && after.ID == info.ID && after.Format == info.Format {
		c.store(model, key, n)
	}
	return n, nil
}

// lookup は、覚えている値を探す(見つかれば、最近使ったものにする)。モデルが前と違えば、覚えているものを全部捨てる。
func (c *tokenCounter) lookup(model string, key cacheKey) (int, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.model != model {
		// キーにモデルが入っているので古い値は使われないが、もう使わないものを残さない
		c.model, c.entries = model, nil
		c.order.Init()
		return 0, false
	}
	e, ok := c.entries[key]
	if !ok {
		return 0, false
	}
	c.order.MoveToFront(e)
	return e.Value.(*cacheEntry).tokens, true
}

// store は、数えた値を覚える。覚える数を超えたら、いちばん長く使っていないものから捨てる(LRU)。
func (c *tokenCounter) store(model string, key cacheKey, tokens int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.model != model {
		return // 数えている間に、別のモデルで数えた値を覚え始めた
	}
	if c.entries == nil {
		c.entries = map[cacheKey]*list.Element{}
	}
	if e, ok := c.entries[key]; ok {
		c.order.MoveToFront(e)
		return
	}
	c.entries[key] = c.order.PushFront(&cacheEntry{key: key, tokens: tokens})
	for c.order.Len() > tokenCacheSize {
		old := c.order.Back()
		c.order.Remove(old)
		delete(c.entries, old.Value.(*cacheEntry).key)
	}
}

func (c *tokenCounter) record(start time.Time, hit bool) {
	c.calls.Add(1)
	if hit {
		c.hits.Add(1)
	}
	c.nanos.Add(int64(time.Since(start)))
}

// promptKey は、モデルと p から、覚えておくときのキー(SHA-256)を作る。
//
// format.Prompt の欄を全部入れる(どれか1つでも違えば、書式を当てた文字列が変わりうる)。
// 欄ごとに長さを前に付けて書くので、「ab」+「c」と「a」+「bc」は違うキーになる。
// 画像は中身ではなく ID(中身のハッシュ。会話の仕組みが入れている)を入れる。何百 KB もある中身を毎回ハッシュしないため。
// 欄が足されたら、ここにも足す(TestPromptKeyCoversFields が欄の数で知らせる)。
func promptKey(model string, p format.Prompt) cacheKey {
	w := keyWriter{sha256.New()}
	w.str(model)
	w.flag(p.Think)
	w.num(len(p.Tools))
	for _, d := range p.Tools {
		w.str(d.Name)
		w.str(d.Description)
		w.str(string(d.Parameters))
	}
	w.num(len(p.Messages))
	for _, m := range p.Messages {
		w.str(m.Role)
		w.str(m.Content)
		w.str(m.Thinking)
		w.str(m.Name)
		w.num(len(m.ToolCalls))
		for _, tc := range m.ToolCalls {
			w.str(tc.Name)
			w.num(len(tc.Args))
			for _, a := range tc.Args {
				w.str(a.Name)
				w.str(a.Value)
			}
			w.str(tc.Raw)
			w.str(tc.Error)
		}
		w.num(len(m.Images))
		for _, img := range m.Images {
			w.str(imageKey(img))
			w.str(img.Format)
		}
	}
	var k cacheKey
	w.h.Sum(k[:0])
	return k
}

// imageKey は、画像を見分ける値。ID が空なら(会話の仕組みを通らずに作った画像)、中身のハッシュを取る。
// ID と中身のハッシュが重ならないよう、頭を分ける
func imageKey(img format.Image) string {
	if img.ID != "" {
		return "id:" + img.ID
	}
	sum := sha256.Sum256(img.Data)
	return "sha256:" + hex.EncodeToString(sum[:])
}

// keyWriter は、欄の区切りが分かるように(長さを前に付けて)ハッシュに書く。
type keyWriter struct{ h hash.Hash }

func (w keyWriter) num(n int) {
	var b [8]byte
	binary.LittleEndian.PutUint64(b[:], uint64(n))
	w.h.Write(b[:])
}

func (w keyWriter) str(s string) {
	w.num(len(s))
	io.WriteString(w.h, s)
}

func (w keyWriter) flag(b bool) {
	if b {
		w.num(1)
	} else {
		w.num(0)
	}
}

// countStats は、ある時点の回数と時間の写し(送信の始めと終わりの差を出すため)。
type countStats struct {
	calls, hits int64
	took        time.Duration
}

func (c *tokenCounter) snapshot() countStats {
	return countStats{calls: c.calls.Load(), hits: c.hits.Load(), took: time.Duration(c.nanos.Load())}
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
