package remote

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
	"uuid"

	"github.com/secondarykey/aibow"
	apiclient "github.com/secondarykey/aibow/api/client"
	"github.com/secondarykey/aibow/store"
)

// 会話の行だけを読む呼び出しが HTTP 越しに使え、無い会話は手元と同じ ErrNotFound になる(0068)。
func TestConversationOnlyOverHTTP(t *testing.T) {
	c, _, _ := newRemote(t)
	ctx := context.Background()
	now := time.Now()
	conv := aibow.Conversation{ID: uuid.NewV7(), Title: "名前", CreatedAt: now, UpdatedAt: now}
	if err := c.CreateConversation(ctx, conv); err != nil {
		t.Fatal(err)
	}
	got, err := c.ConversationOnly(ctx, conv.ID)
	if err != nil || got.Title != "名前" {
		t.Fatalf("会話の行: %+v %v", got, err)
	}
	if _, err := c.ConversationOnly(ctx, uuid.NewV7()); !errors.Is(err, aibow.ErrNotFound) {
		t.Errorf("無い会話: %v", err)
	}
	if c.noConversationOnly.Load() {
		t.Error("新しい aibow-server なのに、古い版の扱いにしている")
	}
}

// 古い aibow-server(ConversationOnly を知らない)につないでも、Conversation で読んで同じ会話を返す。
// 一度断られたら、そのあとは ConversationOnly を呼ばない(0068 の決定事項 11)。
func TestConversationOnlyOldServer(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "server.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	h := Handler(st, func(*http.Request) (uuid.UUID, error) { return aibow.LocalUser, nil })
	// 古い aibow-server は、保存の呼び出しに無い名前を 404(code なし)で断る。今の Handler の断り方と同じ
	var asked atomic.Int32
	old := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/_aibow/store/ConversationOnly" {
			asked.Add(1)
			writeError(w, http.StatusNotFound, "", "保存の呼び出しに無いメソッドです: ConversationOnly")
			return
		}
		h.ServeHTTP(w, r)
	})
	srv := httptest.NewServer(old)
	t.Cleanup(srv.Close)
	c := New(apiclient.New(srv.URL))

	ctx := context.Background()
	now := time.Now()
	conv := aibow.Conversation{ID: uuid.NewV7(), Title: "古いサーバーの会話", CreatedAt: now, UpdatedAt: now}
	if err := c.CreateConversation(ctx, conv); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		got, err := c.ConversationOnly(ctx, conv.ID)
		if err != nil || got.Title != conv.Title {
			t.Fatalf("古いサーバーで会話が読めない: %+v %v", got, err)
		}
	}
	if n := asked.Load(); n != 1 {
		t.Errorf("ConversationOnly を %d 回呼んだ(断られたあとは呼ばない。want 1)", n)
	}
	// 無い会話は、戻した先(Conversation)でも ErrNotFound
	if _, err := c.ConversationOnly(ctx, uuid.NewV7()); !errors.Is(err, aibow.ErrNotFound) {
		t.Errorf("無い会話: %v", err)
	}
}
