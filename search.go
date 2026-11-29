package aibow

// search.go: 会話の中身(発言の本文)で探す(0072)。探すのは保存先(Store.SearchMessages)で、ここは形と抜き出しの作り方。
//
// 探すのは保存しているところで行い、結果(当たった発言の ID と前後の抜き出し)だけを運ぶ。
// 画面に全部の発言を運んで探すと、サーバーモードでは全部を HTTP で送ることになるため。
//
// 方式は、まず SQLite の LIKE '%語%' の部分一致(発言を1件ずつ読む。量に比例して遅くなるが、何文字の語でも引ける)。
// 遅いと分かったら、FTS5 の索引(trigram。3 文字ずつに区切るので、2 文字以下の語は引けない)を足す。メソッドの形は変えない。

import (
	"errors"
	"strings"
	"time"
	"uuid"
)

// SearchLimit は、1回に返す当たった発言の数の上限(0072 の決定事項 8)。画面はこれより1件多く頼み、超えたかを見る
const SearchLimit = 200

// 当たったところ(SearchHit.Field)
const (
	SearchContent  = "content"  // 質問と答えの文
	SearchThinking = "thinking" // 思考(「思考も探す」のときだけ)
)

// ErrSearchUnsupported は、つないだ aibow-server が本文の検索を知らない(古い版)とき(0072 の決定事項 10)。
// 画面はエラーにせず、結果の欄にこの文を出す
var ErrSearchUnsupported = errors.New("この aibow-server では本文を探せません(更新すると探せます)")

// SearchQuery は、本文で探す問い合わせ。
type SearchQuery struct {
	// Text は探す語。前後の空白を除いた文字列を1つの語として、そのまま部分一致で探す(空白で区切って AND にはしない)。空なら探さない
	Text string `json:"text"`
	// Thinking は思考も探すか(初めは探さない)
	Thinking bool `json:"thinking"`
	// Limit は返す発言の数の上限。0 以下なら SearchLimit
	Limit int `json:"limit"`
}

// SearchHit は当たった発言1件。新しい発言の順に並ぶ。
//
// 抜き出しは、当たった語の前(Before)・語(Match)・後ろ(After)に分けて返す。画面は HTML を組み立てずに、Match だけを強調して描く。
// 位置と長さで返さないのは、Go の文字(ルーン)と JavaScript の文字列の数え方(UTF-16)が、絵文字などでずれるため
type SearchHit struct {
	ConversationID uuid.UUID `json:"conversation_id"`
	MessageID      uuid.UUID `json:"message_id"`
	Role           string    `json:"role"`  // user / assistant
	Field          string    `json:"field"` // SearchContent か SearchThinking
	Before         string    `json:"before"`
	Match          string    `json:"match"`
	After          string    `json:"after"`
	CreatedAt      time.Time `json:"created_at"`
}

// excerptRunes は、抜き出しで当たった語の前と後ろに付ける文字数(ルーン。0072 の決定事項 9)
const excerptRunes = 40

// NewSearchHit は、保存先が当たったと判断した発言 m から、当たったところと抜き出しを作る。
// 当たったところは、文に語があれば content、無ければ(思考も探すとき)thinking。
// どちらにも見つからない(保存先の照らし合わせとここの照らし合わせがずれた)ときは、文の頭を抜き出す(当たりは捨てない)
func NewSearchHit(m StoredMessage, q SearchQuery) SearchHit {
	h := SearchHit{ConversationID: m.ConversationID, MessageID: m.ID, Role: m.Role, Field: SearchContent, CreatedAt: m.CreatedAt}
	word := strings.TrimSpace(q.Text)
	text := m.Content
	at := IndexLike(text, word)
	if at < 0 && q.Thinking {
		if i := IndexLike(m.Thinking, word); i >= 0 {
			h.Field, text, at = SearchThinking, m.Thinking, i
		}
	}
	h.Before, h.Match, h.After = excerpt(text, at, len([]rune(word)))
	return h
}

// IndexLike は、text の中で word が最初に始まる位置(ルーンの数)。無ければ -1。
// 大文字小文字は SQLite の LIKE と同じく、ASCII だけを区別しない(全角・ひらがなとカタカナは別の文字。0072 の決定事項 7)。
// 保存先が SQL の LIKE で絞ったのと同じ当たり方で、どこに当たったかを Go で見つけるため
func IndexLike(text, word string) int {
	w := []rune(word)
	if len(w) == 0 {
		return -1
	}
	t := []rune(text)
	for i := 0; i+len(w) <= len(t); i++ {
		ok := true
		for j, r := range w {
			if foldASCII(t[i+j]) != foldASCII(r) {
				ok = false
				break
			}
		}
		if ok {
			return i
		}
	}
	return -1
}

func foldASCII(r rune) rune {
	if 'A' <= r && r <= 'Z' {
		return r + ('a' - 'A')
	}
	return r
}

// excerpt は、text の at(ルーン)から n 文字の語の前後を、excerptRunes 文字ずつ切り出す。切ったところには「…」を付け、改行は空白にする。
// at が負(見つからなかった)なら、頭から切り出して語は空
func excerpt(text string, at, n int) (before, match, after string) {
	t := []rune(text)
	if at < 0 {
		at, n = 0, 0
	}
	start := max(0, at-excerptRunes)
	end := min(len(t), at+n+excerptRunes)
	before = oneLine(string(t[start:at]))
	match = oneLine(string(t[at : at+n]))
	after = oneLine(string(t[at+n : end]))
	if start > 0 {
		before = "…" + before
	}
	if end < len(t) {
		after += "…"
	}
	return before, match, after
}

// oneLine は、改行とタブを空白にし、続いた空白を1つにする(一覧の1行に収めるため)
func oneLine(s string) string {
	var b strings.Builder
	space := false
	for _, r := range s {
		if r == '\n' || r == '\r' || r == '\t' || r == ' ' {
			if !space {
				b.WriteByte(' ')
			}
			space = true
			continue
		}
		space = false
		b.WriteRune(r)
	}
	return b.String()
}

// EscapeLike は、語を LIKE の模様の中で文字として扱う形にする(% と _ と \ の前に \ を付ける。ESCAPE '\' と組で使う)
func EscapeLike(word string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return r.Replace(word)
}
