package aibow

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
	"uuid"

	"github.com/secondarykey/aibow/format"
	"github.com/secondarykey/aibow/tool"
)

// weightGen は、文字によってトークン数が違う Generator(ASCII は 1、それ以外は 2、改行は 3 トークン)。
// 本物のモデルと同じく、トークンと文字数の比が文の種類で違う場合でも、切る長さが今までと同じになるかを見る
type weightGen struct{ *fakeGen }

func (g *weightGen) CountTokens(p format.Prompt) (int, error) {
	g.counted.Add(1)
	n := 0
	for _, r := range testFormat.BuildPrompt(p) {
		switch {
		case r == '\n':
			n += 3
		case r < utf8.RuneSelf:
			n++
		default:
			n += 2
		}
	}
	return n, nil
}

// cutToFitBefore は、0069 より前の探し方(1〜全文字の二分探索)。新しい探し方と同じ長さを選ぶかを比べるために残す
func cutToFitBefore(cs *Conversations, set ConversationSettings, history []StoredMessage, res StoredMessage, target int) (StoredMessage, bool, error) {
	runes := []rune(res.Content)
	var best StoredMessage
	found := false
	lo, hi := 1, len(runes)-1
	for lo <= hi {
		mid := (lo + hi) / 2
		c := res
		c.Content = cutResult(res.ToolResult.Call.Name, runes, mid)
		if c.Content == "" {
			lo = mid + 1
			continue
		}
		n, err := cs.turnTokens(set, append(slices.Clip(history), c))
		if err != nil {
			return res, false, err
		}
		if n <= target {
			best, found = c, true
			lo = mid + 1
		} else {
			hi = mid - 1
		}
	}
	return best, found, nil
}

// cutToFit は、当たりを付けて探しても、今までの探し方と同じ長さを選び、数える回数が減る(0069 の完了の条件 4)
func TestCutToFitSameAsBefore(t *testing.T) {
	var lines strings.Builder
	for i := range 300 {
		fmt.Fprintf(&lines, "%d\t%d 行目: ファイルの中身です。Some English words, too.\n", i+1, i+1)
	}
	var plain strings.Builder
	for i := range 300 {
		fmt.Fprintf(&plain, "出力の %d 行目 output line\n", i+1)
	}
	results := map[string]StoredMessage{
		"read_file の結果":  toolResultOf("read_file", lines.String()),
		"コマンドの結果":        toolResultOf("run_command", plain.String()),
		"改行の無い長い結果":      toolResultOf("fetch_url", strings.Repeat("長い一行の結果 long line ", 400)),
		"read_file の長い行": toolResultOf("read_file", longLines()),
	}
	gens := map[string]func() Generator{
		"1文字 = 1トークン": func() Generator { return &fakeGen{} },
		"文字でトークン数が違う": func() Generator { return &weightGen{fakeGen: &fakeGen{}} },
	}
	for gname, newGen := range gens {
		for rname, res := range results {
			var calls, real [2]int64 // 数えた回数(覚えていた値を使った回も入れる)・そのうち Generator に聞いた回数
			for _, frac := range []int{1, 3, 10, 25, 50, 75, 90, 99} {
				// 数えた値を覚えていない状態から、新旧の探し方を別々に動かす(数える回数を比べるため)
				gNew, gOld := newGen(), newGen()
				csNew := NewConversations(newMemStore(), gNew, AppSettings{Defaults: testDefaults})
				csOld := NewConversations(newMemStore(), gOld, AppSettings{Defaults: testDefaults})
				set := testDefaults
				set.Compact = CompactTruncate
				history := []StoredMessage{{ID: uuid.NewV7(), Role: "user", Content: "読んで", CreatedAt: time.Now()}}
				with, _ := csNew.turnTokens(set, append(slices.Clip(history), res))
				without, _ := csNew.turnTokens(set, history)
				target := without + (with-without)*frac/100
				start, startReal := csNew.counts.snapshot(), counted(gNew)

				got, gotOK, err := csNew.cutToFit(set, history, res, target, with, without)
				if err != nil {
					t.Fatal(err)
				}
				want, wantOK, err := cutToFitBefore(csOld, set, history, res, target)
				if err != nil {
					t.Fatal(err)
				}
				if gotOK != wantOK || got.Content != want.Content {
					t.Errorf("%s・%s・残り %d%%: 切った長さが今までと違います(%d 文字・%v / 今まで %d 文字・%v)",
						gname, rname, frac, utf8.RuneCountInString(got.Content), gotOK, utf8.RuneCountInString(want.Content), wantOK)
				}
				calls[0] += csNew.counts.snapshot().calls - start.calls
				calls[1] += csOld.counts.snapshot().calls
				real[0] += counted(gNew) - startReal
				real[1] += counted(gOld)
			}
			// 比べるのは、本当に数えた回数(新旧とも、同じ内容の候補は覚えた値で済む)
			if real[0] >= real[1] {
				t.Errorf("%s・%s: 数える回数が減っていません(%d 回 / 今まで %d 回)", gname, rname, real[0], real[1])
			}
			t.Logf("%s・%s: 8 通りの残りで、数えた回数 %d 回・うち本当に数えた %d 回(今まで %d 回・%d 回)", gname, rname, calls[0], real[0], calls[1], real[1])
		}
	}
}

// counted は、Generator が本当に数えた回数。
func counted(g Generator) int64 {
	switch g := g.(type) {
	case *fakeGen:
		return g.counted.Load()
	case *weightGen:
		return g.counted.Load()
	}
	return 0
}

// longLines は、1行が長い read_file の結果(行の切れ目が少ないので、切れる所が少ない)。
func longLines() string {
	var b strings.Builder
	for i := range 10 {
		fmt.Fprintf(&b, "%d\t%s\n", i+1, strings.Repeat("長い行 ", 150))
	}
	return b.String()
}

func toolResultOf(name, content string) StoredMessage {
	return StoredMessage{ID: uuid.NewV7(), Role: "tool", Content: content,
		ToolResult: &ToolResult{Call: format.ToolCall{Call: tool.Call{Name: name}}}, CreatedAt: time.Now()}
}

// searchLongest は、当たりがどこにあっても、true になる一番大きい値を返す
func TestSearchLongest(t *testing.T) {
	for _, border := range []int{0, 1, 2, 50, 99, 100} { // border 以下が true(0 なら全部 false、100 なら全部 true)
		for _, guess := range []int{-5, 1, 2, 49, 50, 51, 100, 200} {
			got, err := searchLongest(1, 100, guess, 3, func(k int) (bool, error) { return k <= border, nil })
			if err != nil || got != border {
				t.Errorf("境目 %d・当たり %d: %d を返しました(%v)", border, guess, got, err)
			}
		}
	}
	if got, _ := searchLongest(1, 0, 1, 1, func(int) (bool, error) { return true, nil }); got != 0 {
		t.Errorf("範囲が空なのに %d を返しました", got)
	}
}
