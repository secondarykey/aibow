package store

// search.go: 会話の中身(発言の本文)で探す(0072)。

import (
	"context"
	"strings"

	"github.com/secondarykey/aibow"
)

// SearchMessages は、自分の会話の質問と答えから、語を含む発言を新しい順に探す。
//
// 方式は LIKE '%語%' の部分一致で、索引は使わない(発言を1件ずつ読む)。個人の会話の量なら十分に速く、1 文字の語でも引ける。
// 遅くなったら FTS5(trigram)の索引を足す(0072 の「あとで FTS5 を足すとき」)。
// 持ち主の条件は会話の読み出しと同じ(conversations.owner)。結合して絞るので、ほかの人の会話の発言は当たらない。
// アプリが go build・go test を動かした確認の発言(0078。role は user)は、ユーザーが書いた質問ではないので探さない
func (s *SQLite) SearchMessages(ctx context.Context, q aibow.SearchQuery) ([]aibow.SearchHit, error) {
	owner, err := s.owner(ctx)
	if err != nil {
		return nil, err
	}
	out := []aibow.SearchHit{}
	word := strings.TrimSpace(q.Text)
	if word == "" {
		return out, nil
	}
	limit := q.Limit
	if limit <= 0 {
		limit = aibow.SearchLimit
	}
	// % と _ は LIKE では「何でも」の印なので、\ を付けて文字として探す(\ そのものも \\ にする)
	pattern := "%" + aibow.EscapeLike(word) + "%"
	match := `m.content LIKE ? ESCAPE '\'`
	args := []any{owner, pattern}
	if q.Thinking {
		match = `(m.content LIKE ? ESCAPE '\' OR m.thinking LIKE ? ESCAPE '\')`
		args = append(args, pattern)
	}
	args = append(args, limit)
	// UUIDv7 は先頭が作成時刻なので、ID の降順 = 新しい順
	rows, err := s.db.QueryContext(ctx, `SELECT m.id, m.conversation_id, m.role, m.content, m.thinking, m.created_at
		FROM messages m JOIN conversations c ON c.id = m.conversation_id
		WHERE c.owner = ? AND m.role IN ('user', 'assistant') AND m.check_result IS NULL AND `+match+`
		ORDER BY m.id DESC LIMIT ?`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var m aibow.StoredMessage
		var id, conv, created string
		if err := rows.Scan(&id, &conv, &m.Role, &m.Content, &m.Thinking, &created); err != nil {
			return nil, err
		}
		if m.ID, err = parseID(id); err != nil {
			return nil, err
		}
		if m.ConversationID, err = parseID(conv); err != nil {
			return nil, err
		}
		if m.CreatedAt, err = parseTime(created); err != nil {
			return nil, err
		}
		// どこに当たったかと前後の抜き出しは Go で作る(SQL の LIKE は当たったかしか返さないため)
		out = append(out, aibow.NewSearchHit(m, q))
	}
	return out, rows.Err()
}
