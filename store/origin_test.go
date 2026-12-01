package store

import (
	"context"
	"testing"
	"time"
	"uuid"

	"github.com/secondarykey/aibow"
)

// どこで作った会話か(0074)。作るときに書いたものが、一覧・1つ読む・ほかの人の会話を読むのどれでも返り、UpdateConversation では変わらない
func TestConversationOrigin(t *testing.T) {
	s, _ := openTemp(t)
	now := time.Now()
	c := aibow.Conversation{ID: uuid.NewV7(), Title: "メモ", Origin: aibow.OriginCLI, CreatedAt: now, UpdatedAt: now}
	if err := s.CreateConversation(ctx, c); err != nil {
		t.Fatal(err)
	}
	plain := newConv(t, s, now)

	c.Origin, c.Title = "", "名前を変えた"
	if err := s.UpdateConversation(ctx, c); err != nil {
		t.Fatal(err)
	}
	list, err := s.ListConversations(ctx)
	if err != nil {
		t.Fatal(err)
	}
	got := map[uuid.UUID]string{}
	for _, x := range list {
		got[x.ID] = x.Origin
	}
	if got[c.ID] != aibow.OriginCLI || got[plain.ID] != "" {
		t.Errorf("一覧の出どころ = %v", got)
	}
	one, err := s.ConversationOnly(ctx, c.ID)
	if err != nil || one.Origin != aibow.OriginCLI || one.Title != "名前を変えた" {
		t.Errorf("1つ読む: %+v %v", one, err)
	}
	// 共有された人が読むときも返る
	if err := s.SetConversationShare(ctx, c.ID, aibow.ShareAll, nil, nil); err != nil {
		t.Fatal(err)
	}
	r, err := s.ReadConversation(aibow.WithUser(context.Background(), uuid.NewV7()), c.ID)
	if err != nil || r.Conversation.Origin != aibow.OriginCLI {
		t.Errorf("ReadConversation: %+v %v", r.Conversation, err)
	}
}
