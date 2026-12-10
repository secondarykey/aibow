package store

import (
	"context"
	"slices"
	"testing"
	"time"
	"uuid"

	"github.com/secondarykey/aibow"
)

// addMsg は会話 conv に発言を1件足し、その発言を返す
func addMsg(t *testing.T, s *SQLite, c context.Context, conv uuid.UUID, role, content, thinking string) aibow.StoredMessage {
	t.Helper()
	m := aibow.StoredMessage{ID: uuid.NewV7(), ConversationID: conv, Role: role, Content: content, Thinking: thinking, CreatedAt: time.Now()}
	if err := s.AddMessage(c, m); err != nil {
		t.Fatal(err)
	}
	return m
}

func hitIDs(hits []aibow.SearchHit) []uuid.UUID {
	out := []uuid.UUID{}
	for _, h := range hits {
		out = append(out, h.MessageID)
	}
	return out
}

func search(t *testing.T, s *SQLite, c context.Context, q aibow.SearchQuery) []aibow.SearchHit {
	t.Helper()
	hits, err := s.SearchMessages(c, q)
	if err != nil {
		t.Fatal(err)
	}
	return hits
}

// 質問と答えだけに当たり、ツールの結果・ほかの人の会話には当たらない。新しい順に並ぶ(0072 の完了の条件 1・6)
func TestSearchMessages(t *testing.T) {
	s, _ := openTemp(t)
	now := time.Now()
	c := newConv(t, s, now)
	q1 := addMsg(t, s, ctx, c.ID, "user", "猫の名前を考えて", "")
	a1 := addMsg(t, s, ctx, c.ID, "assistant", "猫ならタマはどうでしょう", "ユーザーは猫を飼っている")
	addMsg(t, s, ctx, c.ID, "tool", "猫.txt の中身", "")
	// 読み込んだファイルの中身には当たらない(発言の文にだけ当たる)
	withFile := aibow.StoredMessage{ID: uuid.NewV7(), ConversationID: c.ID, Role: "user", Content: "これを読んで", CreatedAt: now,
		Files: []aibow.File{{ID: uuid.NewV7(), Kind: aibow.FileText, Name: "a.txt", Data: []byte("猫の話")}}}
	if err := s.AddMessage(ctx, withFile); err != nil {
		t.Fatal(err)
	}

	// ほかの人の会話(同じ語を含む)
	other := aibow.WithUser(context.Background(), uuid.NewV7())
	oc := aibow.Conversation{ID: uuid.NewV7(), Title: "ほかの人", CreatedAt: now, UpdatedAt: now}
	if err := s.CreateConversation(other, oc); err != nil {
		t.Fatal(err)
	}
	theirs := addMsg(t, s, other, oc.ID, "user", "うちの猫", "")

	for _, word := range []string{"猫", "猫の", "猫の名前"} { // 1 文字・2 文字・3 文字以上
		got := hitIDs(search(t, s, ctx, aibow.SearchQuery{Text: word}))
		var want []uuid.UUID
		if word == "猫" {
			want = []uuid.UUID{a1.ID, q1.ID} // 新しい順
		} else {
			want = []uuid.UUID{q1.ID}
		}
		if !slices.Equal(got, want) {
			t.Errorf("「%s」: got %v want %v", word, got, want)
		}
	}
	// ほかの人からは、その人の会話だけが当たる
	if got := hitIDs(search(t, s, other, aibow.SearchQuery{Text: "猫"})); !slices.Equal(got, []uuid.UUID{theirs.ID}) {
		t.Errorf("ほかの人: got %v", got)
	}
	// 抜き出しと当たったところ
	h := search(t, s, ctx, aibow.SearchQuery{Text: "タマ"})
	if len(h) != 1 || h[0].Before != "猫なら" || h[0].Match != "タマ" || h[0].After != "はどうでしょう" || h[0].Field != aibow.SearchContent ||
		h[0].Role != "assistant" || h[0].ConversationID != c.ID {
		t.Errorf("抜き出し: %+v", h)
	}
	// 空の語は探さない(空白だけも)
	if got := search(t, s, ctx, aibow.SearchQuery{Text: "  "}); len(got) != 0 {
		t.Errorf("空の語で当たった: %+v", got)
	}
	// ASCII は大文字小文字を区別しない(SQLite の LIKE のまま)。全角は別の文字
	addMsg(t, s, ctx, c.ID, "user", "Go の Context について", "")
	if got := search(t, s, ctx, aibow.SearchQuery{Text: "context"}); len(got) != 1 || got[0].Match != "Context" {
		t.Errorf("大文字小文字: %+v", got)
	}
	if got := search(t, s, ctx, aibow.SearchQuery{Text: "Ｃｏｎｔｅｘｔ"}); len(got) != 0 {
		t.Errorf("全角で当たった: %+v", got)
	}
}

// 「思考も探す」のときだけ、思考だけに当たった発言も出る(完了の条件 2)
func TestSearchMessagesThinking(t *testing.T) {
	s, _ := openTemp(t)
	c := newConv(t, s, time.Now())
	m := addMsg(t, s, ctx, c.ID, "assistant", "答え", "まず前提を整理する")
	if got := search(t, s, ctx, aibow.SearchQuery{Text: "前提"}); len(got) != 0 {
		t.Errorf("思考を探さないのに当たった: %+v", got)
	}
	got := search(t, s, ctx, aibow.SearchQuery{Text: "前提", Thinking: true})
	if len(got) != 1 || got[0].MessageID != m.ID || got[0].Field != aibow.SearchThinking || got[0].Match != "前提" {
		t.Errorf("思考: %+v", got)
	}
	// 文にも思考にもあれば、文に当たったことにする
	addMsg(t, s, ctx, c.ID, "assistant", "前提はこうです", "前提を考える")
	got = search(t, s, ctx, aibow.SearchQuery{Text: "前提", Thinking: true})
	if len(got) != 2 || got[0].Field != aibow.SearchContent {
		t.Errorf("文と思考の両方: %+v", got)
	}
}

// % と _ と \ は文字として探す(完了の条件 5)
func TestSearchMessagesEscape(t *testing.T) {
	s, _ := openTemp(t)
	c := newConv(t, s, time.Now())
	pct := addMsg(t, s, ctx, c.ID, "user", "進み具合は 50% です", "")
	under := addMsg(t, s, ctx, c.ID, "user", "名前は snake_case で", "")
	back := addMsg(t, s, ctx, c.ID, "user", `パスは C:\tmp`, "")
	addMsg(t, s, ctx, c.ID, "user", "50 円と snakeXcase と C:tmp", "") // 模様の印として扱うと当たってしまう文
	for word, want := range map[string]uuid.UUID{"50%": pct.ID, "e_c": under.ID, `:\t`: back.ID} {
		if got := hitIDs(search(t, s, ctx, aibow.SearchQuery{Text: word})); !slices.Equal(got, []uuid.UUID{want}) {
			t.Errorf("「%s」: got %v want %v", word, got, want)
		}
	}
	if got := search(t, s, ctx, aibow.SearchQuery{Text: "%"}); len(got) != 1 {
		t.Errorf("「%%」だけ: %d 件", len(got))
	}
}

// 上限まで、新しい順に返す
func TestSearchMessagesLimit(t *testing.T) {
	s, _ := openTemp(t)
	c := newConv(t, s, time.Now())
	var all []uuid.UUID
	for range 5 {
		all = append(all, addMsg(t, s, ctx, c.ID, "user", "同じ語", "").ID)
	}
	got := hitIDs(search(t, s, ctx, aibow.SearchQuery{Text: "同じ", Limit: 3}))
	if want := []uuid.UUID{all[4], all[3], all[2]}; !slices.Equal(got, want) {
		t.Errorf("上限: got %v want %v", got, want)
	}
	if got := search(t, s, ctx, aibow.SearchQuery{Text: "同じ"}); len(got) != 5 {
		t.Errorf("上限なし(既定の %d): %d 件", aibow.SearchLimit, len(got))
	}
}

// 確認の発言(版 26。0078)は、記録が読み書きでき、本文の検索には当たらない(ユーザーが書いた質問ではないため)
func TestCheckMessage(t *testing.T) {
	s, _ := openTemp(t)
	c := newConv(t, s, time.Now())
	q := addMsg(t, s, ctx, c.ID, "user", "テストを直して", "")
	check := aibow.StoredMessage{ID: uuid.NewV7(), ConversationID: c.ID, Role: "user", Content: "The check failed. --- FAIL: TestAdd",
		Check: &aibow.Check{Command: "go build ./... && go test ./...", Code: 1, Sec: 2.5, Round: 3, Stopped: true}, CreatedAt: time.Now()}
	if err := s.AddMessage(ctx, check); err != nil {
		t.Fatal(err)
	}
	_, ms, err := s.Conversation(ctx, c.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(ms) != 2 || ms[0].Check != nil || ms[1].Check == nil || *ms[1].Check != *check.Check {
		t.Fatalf("確認の記録: %+v", ms)
	}
	if hits := search(t, s, ctx, aibow.SearchQuery{Text: "TestAdd"}); len(hits) != 0 {
		t.Errorf("確認の発言が検索に当たりました: %v", hitIDs(hits))
	}
	if hits := search(t, s, ctx, aibow.SearchQuery{Text: "直して"}); !slices.Equal(hitIDs(hits), []uuid.UUID{q.ID}) {
		t.Errorf("ふつうの発言が当たりません: %v", hitIDs(hits))
	}
}
