package remote

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
	"uuid"

	"github.com/secondarykey/aibow"
	apiclient "github.com/secondarykey/aibow/api/client"
)

// 本文の検索が HTTP 越しに使え、手元と同じ当たりと抜き出しが届く(0072)
func TestSearchMessagesOverHTTP(t *testing.T) {
	c, _, _ := newRemote(t)
	ctx := context.Background()
	now := time.Now()
	conv := aibow.Conversation{ID: uuid.NewV7(), Title: "t", CreatedAt: now, UpdatedAt: now}
	if err := c.CreateConversation(ctx, conv); err != nil {
		t.Fatal(err)
	}
	m := aibow.StoredMessage{ID: uuid.NewV7(), ConversationID: conv.ID, Role: "assistant", Content: "答えは <b>50%</b>", Thinking: "思考の語", CreatedAt: now}
	if err := c.AddMessage(ctx, m); err != nil {
		t.Fatal(err)
	}
	hits, err := c.SearchMessages(ctx, aibow.SearchQuery{Text: "50%"})
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 1 || hits[0].MessageID != m.ID || hits[0].Before != "答えは <b>" || hits[0].Match != "50%" || hits[0].After != "</b>" {
		t.Errorf("当たり: %+v", hits)
	}
	hits, err = c.SearchMessages(ctx, aibow.SearchQuery{Text: "思考の", Thinking: true})
	if err != nil || len(hits) != 1 || hits[0].Field != aibow.SearchThinking {
		t.Errorf("思考: %+v %v", hits, err)
	}
	hits, err = c.SearchMessages(ctx, aibow.SearchQuery{Text: "無い語"})
	if err != nil || hits == nil || len(hits) != 0 {
		t.Errorf("当たらない語は空の配列: %#v %v", hits, err)
	}
}

// 古い aibow-server(SearchMessages を知らない)では、ErrSearchUnsupported で知らせる(決定事項 10)
func TestSearchMessagesOldServer(t *testing.T) {
	old := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// 古い aibow-server は、保存の呼び出しに無い名前を 404(code なし)で断る。今の Handler の断り方と同じ
		writeError(w, http.StatusNotFound, "", "保存の呼び出しに無いメソッドです: SearchMessages")
	})
	srv := httptest.NewServer(old)
	t.Cleanup(srv.Close)
	c := New(apiclient.New(srv.URL))
	if _, err := c.SearchMessages(context.Background(), aibow.SearchQuery{Text: "語"}); !errors.Is(err, aibow.ErrSearchUnsupported) {
		t.Errorf("古いサーバー: %v", err)
	}
}
