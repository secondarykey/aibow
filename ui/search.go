package ui

// search.go: 画面から呼ぶ、会話の中身(発言の本文)で探すメソッド(0072)。

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/secondarykey/aibow"
	"github.com/secondarykey/aibow/log"
)

// SearchResult は本文で探した結果(一覧の「本文に当たった会話」)。
type SearchResult struct {
	Hits []aibow.SearchHit `json:"hits"` // 当たった発言(新しい順。最大 aibow.SearchLimit 件)
	// More は、上限を超えて当たった(画面に「多いので一部だけ出しています」と出す)
	More bool `json:"more"`
	// Unsupported は、探せないときの知らせ(古い aibow-server。エラーにせず結果の欄に出す)。探せたら空
	Unsupported string `json:"unsupported,omitempty"`
}

// SearchMessages は、自分の会話の質問と答え(thinking なら思考も)から text を含む発言を探す。
// アプリモードは手元の aibow.db、サーバーモードのアプリとブラウザは aibow-server の server.db で探し、同じ形で返す
func (s *Service) SearchMessages(ctx context.Context, text string, thinking bool) (SearchResult, error) {
	if s.startupErr != nil {
		return SearchResult{}, s.startupErr
	}
	res := SearchResult{Hits: []aibow.SearchHit{}}
	text = strings.TrimSpace(text)
	if text == "" {
		return res, nil
	}
	start := time.Now()
	// 1件多く頼み、上限を超えたかを見る(数えるための SQL をもう1回流さない)
	hits, err := s.store.SearchMessages(ctx, aibow.SearchQuery{Text: text, Thinking: thinking, Limit: aibow.SearchLimit + 1})
	if errors.Is(err, aibow.ErrSearchUnsupported) {
		res.Unsupported = err.Error()
		return res, nil
	}
	if err != nil {
		return SearchResult{}, err
	}
	if len(hits) > aibow.SearchLimit {
		hits, res.More = hits[:aibow.SearchLimit], true
	}
	res.Hits = hits
	// LIKE は発言を全部読むので、量に比例して遅くなる。FTS5 の索引が要るかを、実際の DB の時間で見るためのログ(0072 の決定事項 13)
	log.Debugf("本文で探しました(%d 文字・思考も探す %v):%d 件・%.3f 秒", len([]rune(text)), thinking, len(hits), time.Since(start).Seconds())
	return res, nil
}
