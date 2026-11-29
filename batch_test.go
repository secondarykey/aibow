package aibow

import (
	"testing"
	"time"
)

// 断片は前に送ってから interval がたつまで溜まり、種類が変わる前と Flush で必ず送られる(0068)。
func TestTextBatcher(t *testing.T) {
	type sent struct{ kind, text string }
	var got []sent
	b := newTextBatcher(50*time.Millisecond, func(kind, text string) { got = append(got, sent{kind, text}) })
	clock := time.Unix(0, 0)
	b.now = func() time.Time { return clock }
	at := func(ms int) { clock = time.Unix(0, 0).Add(time.Duration(ms) * time.Millisecond) }

	at(0)
	b.Add("thinking", "a") // 最初の断片はすぐ送る
	at(10)
	b.Add("thinking", "b")
	at(20)
	b.Add("thinking", "c")
	at(30)
	b.Add("content", "X") // 種類が変わる:溜めた bc を先に送り、X は 50 ミリ秒たっていないので溜める
	at(60)
	b.Add("content", "Y") // 前に送ったのは 30 ミリ秒なので、まだ溜める
	at(85)
	b.Add("content", "Z") // 30 から 55 ミリ秒たったので XYZ を送る
	at(90)
	b.Add("content", "!")
	b.Flush() // 終わったら残りを必ず送る
	b.Flush() // 何も無ければ送らない

	want := []sent{{"thinking", "a"}, {"thinking", "bc"}, {"content", "XYZ"}, {"content", "!"}}
	if len(got) != len(want) {
		t.Fatalf("送った回数が %d 回(want %d): %v", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("%d 回目 = %v, want %v", i+1, got[i], want[i])
		}
	}
	if b.pieces != 7 || b.sent != 4 {
		t.Errorf("断片 %d 個・送った %d 回, want 7・4", b.pieces, b.sent)
	}
}
