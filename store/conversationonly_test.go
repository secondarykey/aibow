package store

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"
	"uuid"

	"github.com/secondarykey/aibow"
)

// 会話の行だけを読む(0068)。Conversation と同じ会話が返り、ほかの人の会話は無い会話と同じ。
func TestConversationOnly(t *testing.T) {
	s, _ := openTemp(t)
	now := time.Now()
	c := newConv(t, s, now)
	if err := s.AddMessage(ctx, aibow.StoredMessage{ID: uuid.NewV7(), ConversationID: c.ID, Role: "user", Content: "質問", CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetConversationShare(ctx, c.ID, aibow.ShareAll, nil, nil); err != nil {
		t.Fatal(err)
	}

	full, _, err := s.Conversation(ctx, c.ID)
	if err != nil {
		t.Fatal(err)
	}
	only, err := s.ConversationOnly(ctx, c.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(only, full) {
		t.Errorf("Conversation と違う:\n only %+v\n full %+v", only, full)
	}
	if only.Share != aibow.ShareAll {
		t.Errorf("共有の範囲が読めていない: %q", only.Share)
	}

	other := aibow.WithUser(context.Background(), uuid.NewV7())
	if _, err := s.ConversationOnly(other, c.ID); !errors.Is(err, aibow.ErrNotFound) {
		t.Errorf("ほかの人の会話を読めてしまう: %v", err)
	}
	if _, err := s.ConversationOnly(ctx, uuid.NewV7()); !errors.Is(err, aibow.ErrNotFound) {
		t.Errorf("無い会話: %v", err)
	}
}
