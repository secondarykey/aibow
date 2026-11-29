package ui

import (
	"context"
	"sync/atomic"
	"testing"
	"uuid"

	"github.com/secondarykey/aibow"
)

// readCounter は、保存先が会話を発言ごと読んだ回数を数える(0068)。ほかのメソッドはそのまま渡す
type readCounter struct {
	aibow.Store
	full atomic.Int32
}

func (r *readCounter) Conversation(ctx context.Context, id uuid.UUID) (aibow.Conversation, []aibow.StoredMessage, error) {
	r.full.Add(1)
	return r.Store.Conversation(ctx, id)
}

// 会話を開くと、保存先から会話を読むのは1回(メーターの計算に、読んだ発言をそのまま渡す。0068 の完了の条件 3)。
// メーターは今までどおり出る
func TestOpenReadsOnce(t *testing.T) {
	var rc *readCounter
	w := newTestWeb(t, func(o *Options) {
		rc = &readCounter{Store: o.Store}
		o.Store = rc
	})
	events := w.openEvents(t)
	c := w.newConversation(t)
	w.mustCall(t, nil, "Send", c.ID, "こんにちは?", nil)
	until(t, events, "done")

	rc.full.Store(0)
	var d ConversationDetail
	w.mustCall(t, &d, "Conversation", c.ID)
	if n := rc.full.Load(); n != 1 {
		t.Errorf("会話を開いたときに、会話を発言ごと %d 回読んだ(want 1)", n)
	}
	if len(d.Messages) != 2 || d.Usage == nil || d.Usage.Tokens == 0 {
		t.Errorf("発言とメーター: %d 件・%+v", len(d.Messages), d.Usage)
	}
}
