package aibow

import (
	"context"
	"encoding/json"
	"reflect"
	"sync"
	"testing"
	"uuid"

	"github.com/secondarykey/aibow/engine"
	"github.com/secondarykey/aibow/format"
	"github.com/secondarykey/aibow/tool"
)

// 同じ内容を2回数えると、2回目は Generator に聞かない。モデルが変わると数え直す。エラーは覚えない(0069 の完了の条件 1)
func TestCountRemembers(t *testing.T) {
	g := &fakeGen{blind: []string{"file:blind"}}
	cs, _ := newTestConversations(t, g)
	p := format.Prompt{Messages: []format.Message{{Role: "user", Content: "こんにちは"}}}

	first, err := cs.count(p)
	if err != nil {
		t.Fatal(err)
	}
	again, err := cs.count(p)
	if err != nil || again != first {
		t.Fatalf("2回目の数が違います: %d / %d (%v)", again, first, err)
	}
	if n := g.counted.Load(); n != 1 {
		t.Errorf("同じ内容を2回数えたのに、Generator に %d 回聞きました", n)
	}

	// モデルが変わったら数え直す(同じ文章でも、モデルが違えばトークン数が変わる)
	g.model = "file:other"
	if _, err := cs.count(p); err != nil {
		t.Fatal(err)
	}
	if n := g.counted.Load(); n != 2 {
		t.Errorf("モデルが変わったのに数え直していません(%d 回)", n)
	}

	// 数えられなかったもの(画像を読めないモデルで画像を数えた)は覚えず、毎回聞く
	g.model = "file:blind"
	img := format.Prompt{Messages: []format.Message{{Role: "user", Content: "見て", Images: []format.Image{{ID: "a", Data: []byte{1}}}}}}
	before := g.counted.Load()
	for range 2 {
		if _, err := cs.count(img); err == nil {
			t.Fatal("画像を読めないモデルで数えられてしまいました")
		}
	}
	if n := g.counted.Load() - before; n != 2 {
		t.Errorf("エラーになった数え方を覚えています(2回のうち %d 回だけ聞いた)", n)
	}

	// 送信の終わりのログに使う回数:覚えていた値を使ったのは最初の2回目だけ
	if s := cs.counts.snapshot(); s.calls != 5 || s.hits != 1 {
		t.Errorf("数えた回数 %d 回(覚えていた値 %d 回)。5 回(1 回)のはずです", s.calls, s.hits)
	}
}

// モデルが無い(Info が nil)ときは、覚えずに今までどおり数える
func TestCountWithoutModel(t *testing.T) {
	g := &lostModelGen{fakeGen: &fakeGen{}}
	var c tokenCounter
	p := format.Prompt{Messages: []format.Message{{Role: "user", Content: "a"}}}
	for range 2 {
		c.count(g, p)
	}
	if n := g.counted.Load(); n != 2 {
		t.Errorf("モデルが無いのに覚えた値を使いました(%d 回聞いた)", n)
	}
}

// lostModelGen は、数えられるのにモデルの情報が無い Generator(サーバーがモデルを入れ替えている途中のような)。
type lostModelGen struct{ *fakeGen }

func (g *lostModelGen) Info() *engine.ModelInfo { return nil }

// 覚える数を超えたら、いちばん長く使っていないものから捨てる
func TestCountForgetsOldest(t *testing.T) {
	g := &fakeGen{}
	var c tokenCounter
	prompt := func(i int) format.Prompt {
		return format.Prompt{Messages: []format.Message{{Role: "user", Content: string(rune('a' + i%26)), Name: string(rune(i))}}}
	}
	for i := range tokenCacheSize {
		c.count(g, prompt(i))
	}
	c.count(g, prompt(0))              // 0 は最近使ったものになる
	c.count(g, prompt(tokenCacheSize)) // 1つあふれて、いちばん古い 1 が捨てられる
	before := g.counted.Load()
	c.count(g, prompt(0))
	if g.counted.Load() != before {
		t.Error("最近使ったものが捨てられました")
	}
	c.count(g, prompt(1))
	if g.counted.Load() != before+1 {
		t.Error("いちばん古いものが捨てられていません")
	}
	if c.order.Len() != tokenCacheSize || len(c.entries) != tokenCacheSize {
		t.Errorf("覚えている数が %d / %d です(%d のはず)", c.order.Len(), len(c.entries), tokenCacheSize)
	}
}

// どの欄が1つ違っても違うキーになる。画像は中身でなく ID で見分ける(0069 の完了の条件 2)
func TestPromptKeyDiffers(t *testing.T) {
	base := func() format.Prompt {
		return format.Prompt{
			Messages: []format.Message{
				{Role: "user", Content: "読んで", Images: []format.Image{{ID: "img1", Format: "image/png", Data: []byte{1, 2}}}},
				{Role: "assistant", Content: "読みます", Thinking: "考え", ToolCalls: []format.ToolCall{{Call: tool.Call{Name: "read_file", Args: []tool.Arg{{Name: "path", Value: "a.txt"}}}}}},
				{Role: "tool", Content: "中身", Name: "read_file"},
			},
			Tools: []tool.Def{{Name: "read_file", Description: "read", Parameters: json.RawMessage(`{"type":"object"}`)}},
			Think: true,
		}
	}
	key := promptKey("m", base())
	changes := map[string]func(p *format.Prompt){
		"発言の文":       func(p *format.Prompt) { p.Messages[0].Content = "読んでね" },
		"役割":         func(p *format.Prompt) { p.Messages[2].Role = "user" },
		"思考":         func(p *format.Prompt) { p.Messages[1].Thinking = "考えた" },
		"ツールの名前(発言)": func(p *format.Prompt) { p.Messages[2].Name = "list_files" },
		"呼び出しの名前":    func(p *format.Prompt) { p.Messages[1].ToolCalls[0].Name = "write_file" },
		"呼び出しの引数":    func(p *format.Prompt) { p.Messages[1].ToolCalls[0].Args[0].Value = "b.txt" },
		"呼び出しの生の文字":  func(p *format.Prompt) { p.Messages[1].ToolCalls[0].Raw = "<tool_call>" },
		"呼び出しの崩れ":    func(p *format.Prompt) { p.Messages[1].ToolCalls[0].Error = "崩れ" },
		"ツールの定義":     func(p *format.Prompt) { p.Tools[0].Description = "read a file" },
		"ツールの数":      func(p *format.Prompt) { p.Tools = nil },
		"思考させるか":     func(p *format.Prompt) { p.Think = false },
		"画像の ID":     func(p *format.Prompt) { p.Messages[0].Images[0].ID = "img2" },
		"発言の数":       func(p *format.Prompt) { p.Messages = p.Messages[:2] },
		// 区切り:「読んで」+「」と「読ん」+「で」が同じキーにならない
		"欄の区切り": func(p *format.Prompt) { p.Messages[0].Content, p.Messages[0].Role = "読ん", "userで" },
	}
	for name, change := range changes {
		p := base()
		change(&p)
		if promptKey("m", p) == key {
			t.Errorf("%s が違うのに、同じキーになりました", name)
		}
	}
	if promptKey("other", base()) == key {
		t.Error("モデルが違うのに、同じキーになりました")
	}

	// 画像の中身が違っても、ID が同じなら同じキー(中身を毎回ハッシュしない)
	p := base()
	p.Messages[0].Images[0].Data = []byte{9, 9, 9}
	if promptKey("m", p) != key {
		t.Error("画像の ID が同じなのに、中身でキーが変わりました")
	}
	// ID が空なら中身で見分ける
	a, b := base(), base()
	a.Messages[0].Images[0].ID, b.Messages[0].Images[0].ID = "", ""
	b.Messages[0].Images[0].Data = []byte{3}
	if promptKey("m", a) == promptKey("m", b) {
		t.Error("ID の無い画像の中身が違うのに、同じキーになりました")
	}
}

// format.Prompt などに欄が足されたら落ちる。落ちたら promptKey に足す欄が無いかを見直し、数を直す(0069 の決定事項 3)
func TestPromptKeyCoversFields(t *testing.T) {
	want := map[reflect.Type]int{
		reflect.TypeFor[format.Prompt]():   3, // Messages・Tools・Think
		reflect.TypeFor[format.Message]():  6, // Role・Content・Thinking・ToolCalls・Name・Images
		reflect.TypeFor[format.Image]():    3, // ID・Format・Data(Data は ID で代える)
		reflect.TypeFor[format.ToolCall](): 3, // Call・Raw・Error
		reflect.TypeFor[tool.Call]():       2, // Name・Args
		reflect.TypeFor[tool.Arg]():        2, // Name・Value
		reflect.TypeFor[tool.Def]():        3, // Name・Description・Parameters
	}
	for typ, n := range want {
		if typ.NumField() != n {
			t.Errorf("%s の欄が %d 個になりました(%d 個のはず)。promptKey(count_cache.go)に足す欄が無いかを見直してください", typ, typ.NumField(), n)
		}
	}
}

// safeGen は、生成と作業領域で何も記録しない Generator(並んだ送信で、fakeGen の記録がぶつからないように)。
type safeGen struct{ *fakeGen }

func (g *safeGen) EnsureContextSize(int) (bool, error) { return false, nil }

func (g *safeGen) Generate(ctx context.Context, p format.Prompt, opt engine.GenerateOptions,
	onPrompt func(string), onThinking, onContent func(string)) (format.Output, engine.GenerateStats, error) {
	onContent("ok")
	return format.Output{Content: "ok"}, engine.GenerateStats{GenTokens: 1, StopReason: "eos"}, nil
}

// 並んだ送信とメーターで同時に数えても壊れない(0069 の完了の条件 3。go test -race で確かめる)
func TestCountConcurrent(t *testing.T) {
	g := &safeGen{fakeGen: &fakeGen{}}
	cs := NewConversations(newMemStore(), g, AppSettings{Defaults: testDefaults})
	users := []context.Context{WithUser(context.Background(), uuid.NewV7()), WithUser(context.Background(), uuid.NewV7())}
	var convs []Conversation
	for _, u := range users {
		set := testDefaults
		set.Compact = CompactTruncate
		set.HistoryTokens = 1900 // 数回送ると上限を超えて(システムプロンプトとツールの定義で 1700 文字ほど)、truncate の二分探索でも数えるように
		c, err := cs.Create(u, &set)
		if err != nil {
			t.Fatal(err)
		}
		convs = append(convs, c)
	}
	var wg sync.WaitGroup
	for i, u := range users {
		wg.Go(func() {
			for range 5 {
				cs.Send(u, convs[i].ID, "同時に送る質問です。少し長めに書いておきます。", nil, func(ev ChatEvent) {
					if ev.Type == "error" {
						t.Errorf("送信がエラーになりました: %s", ev.Error)
					}
				})
			}
		})
		wg.Go(func() {
			for range 20 {
				if _, err := cs.Usage(u, convs[i].ID); err != nil {
					t.Errorf("メーターを出せません: %v", err)
				}
			}
		})
	}
	wg.Wait()
	if s := cs.counts.snapshot(); s.hits == 0 {
		t.Errorf("覚えていた値を一度も使っていません(%d 回数えた)", s.calls)
	}
}
