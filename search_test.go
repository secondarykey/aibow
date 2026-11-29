package aibow

import (
	"strings"
	"testing"
)

// 抜き出しは当たった語の前後を約 40 文字ずつ。切ったところに「…」、改行は空白(0072 の決定事項 9)
func TestNewSearchHitExcerpt(t *testing.T) {
	long := strings.Repeat("あ", 50) + "\n目印\n" + strings.Repeat("い", 50)
	h := NewSearchHit(StoredMessage{Role: "user", Content: long}, SearchQuery{Text: " 目印 "})
	if h.Match != "目印" || h.Field != SearchContent {
		t.Fatalf("語: %+v", h)
	}
	if want := "…" + strings.Repeat("あ", 39) + " "; h.Before != want {
		t.Errorf("前: %q want %q", h.Before, want)
	}
	if want := " " + strings.Repeat("い", 39) + "…"; h.After != want {
		t.Errorf("後ろ: %q want %q", h.After, want)
	}
	// 短い文は切らない(「…」を付けない)。続いた空白は1つにする
	h = NewSearchHit(StoredMessage{Content: "前\n\n  目印  後ろ"}, SearchQuery{Text: "目印"})
	if h.Before != "前 " || h.After != " 後ろ" {
		t.Errorf("短い文: %+v", h)
	}
	// 絵文字があっても文字(ルーン)で数える
	h = NewSearchHit(StoredMessage{Content: "😀😀目印😀"}, SearchQuery{Text: "目印"})
	if h.Before != "😀😀" || h.Match != "目印" || h.After != "😀" {
		t.Errorf("絵文字: %+v", h)
	}
}

// 思考も探すとき、文に無ければ思考に当たったことにする
func TestNewSearchHitThinking(t *testing.T) {
	m := StoredMessage{Role: "assistant", Content: "答え", Thinking: "考えた筋道"}
	if h := NewSearchHit(m, SearchQuery{Text: "筋道", Thinking: true}); h.Field != SearchThinking || h.Match != "筋道" {
		t.Errorf("思考: %+v", h)
	}
	// 照らし合わせがずれて見つからないときは、文の頭を抜き出す(当たりは捨てない)
	if h := NewSearchHit(m, SearchQuery{Text: "無い語"}); h.Field != SearchContent || h.Match != "" || h.After != "答え" {
		t.Errorf("見つからない: %+v", h)
	}
}

// 大文字小文字は ASCII だけ区別しない(SQLite の LIKE と同じ)
func TestIndexLike(t *testing.T) {
	cases := []struct {
		text, word string
		want       int
	}{
		{"Hello World", "world", 6},
		{"日本語の Go", "go", 5},
		{"ＡＢＣ", "ａｂｃ", -1}, // 全角は区別する
		{"かな", "カナ", -1},
		{"abc", "", -1},
		{"ab", "abc", -1},
	}
	for _, c := range cases {
		if got := IndexLike(c.text, c.word); got != c.want {
			t.Errorf("IndexLike(%q, %q) = %d want %d", c.text, c.word, got, c.want)
		}
	}
}

func TestEscapeLike(t *testing.T) {
	if got := EscapeLike(`50%_a\b`); got != `50\%\_a\\b` {
		t.Errorf("EscapeLike: %q", got)
	}
}
