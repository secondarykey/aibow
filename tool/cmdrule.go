package tool

// cmdrule.go: run_command のコマンドを区切って「頭」を取り出し、許可の文字列(`go test *`)と照らす(0076)。
//
// 確認をツールの名前ではなく操作の単位で決めるための部品。Claude Code の許可のルール `Bash(go test *)` と同じ考え方で、
// 「go test で始まるコマンドは聞かない」のように決める。
//
// シェルのコマンドは、引用符・リダイレクト・変数・コマンドの置き換えで、見た目と実際に動くものが変わる。
// しかも run_command は Windows では cmd.exe、ほかでは sh で動き、引用符やエスケープの決まりが違う。
// ここでは完全には読まず、どちらのシェルで読んでも同じに区切れると言えるものだけを区切る。
// 迷うもの(リダイレクト・変数・置き換え・片方のシェルでしか引用符にならないもの)は、頭が許されていても「いつも聞く」に倒す。
// 聞きすぎても困るのは手間だけだが、聞かなさすぎると、許していないコマンドが動いてしまうため。

import (
	"fmt"
	"slices"
	"strings"
)

// CommandParts は、コマンドの行を区切った結果。
type CommandParts struct {
	// Segments は、&&・||・;・|・&・改行で区切ったそれぞれの語(空白で分けたもの。引用符は付いたまま)。
	// 引用符が閉じていないなど、区切れなかったときは空
	Segments [][]string
	// Ask は、頭が許されていても聞く理由(リダイレクト・変数など)。空なら、区切りに迷いが無い
	Ask string
}

// Heads は、区切ったそれぞれの頭(CommandHead)。同じ頭は1つにまとめ、出てきた順に並べる。
func (p CommandParts) Heads() []string {
	var out []string
	for _, seg := range p.Segments {
		if h := CommandHead(seg); !slices.Contains(out, h) {
			out = append(out, h)
		}
	}
	return out
}

// SplitCommand は、コマンドの行を区切る。
//
// 区切るのは引用符の外の &&・||・;・|・&・改行(cmd.exe では ; は区切りではないが、区切って見るほうが聞く側に倒れるので区切る)。
// 次のものがあれば Ask に理由を入れる(区切りは返すので、確認のカードで頭を覚えることはできる):
//
//   - > と < のリダイレクト(cmd.exe では ' は引用符ではないので、'…' の中にあっても効く)
//   - ` と $(…) のコマンドの置き換え、$ の変数(sh では "…" の中でも効く)
//   - %…% と !…! の変数(cmd.exe では "…" の中でも効く)
//   - ^(cmd.exe のエスケープ。sh では普通の文字なので、^& の読み方が分かれる)
//   - \ のあとの記号・空白(sh のエスケープ。cmd.exe では普通の文字なので、読み方が分かれる。C:\Go\bin のようなパスは聞かない)
//   - ( と )(まとめて動かす・サブシェル)
//   - '…' の中の、cmd.exe で意味のある記号(cmd.exe では ' が引用符にならないため)
//   - 区切りの前後が空のもの(go test &&)
//
// 引用符が閉じていないものは、区切れないので Segments も空にする。
func SplitCommand(line string) CommandParts {
	s := splitter{}
	s.run(strings.TrimSpace(line))
	return s.result()
}

// splitter は SplitCommand の中身(1文字ずつ読む)。
type splitter struct {
	segs    [][]string
	words   []string
	word    strings.Builder
	inWord  bool
	ask     string
	broken  bool // 引用符が閉じていない
	empty   bool // 区切りの前後が空
	percent int  // % の数(cmd.exe は "…" の中でも %…% を変数にする)
	bang    int  // ! の数(遅延展開の !…!)
}

func (s *splitter) askFor(reason string) {
	if s.ask == "" {
		s.ask = reason
	}
}

func (s *splitter) add(r rune) {
	s.word.WriteRune(r)
	s.inWord = true
}

func (s *splitter) endWord() {
	if s.inWord {
		s.words = append(s.words, s.word.String())
		s.word.Reset()
		s.inWord = false
	}
}

func (s *splitter) endSegment() {
	s.endWord()
	if len(s.words) == 0 {
		s.empty = true
	} else {
		s.segs = append(s.segs, s.words)
	}
	s.words = nil
}

// escapedSpecial は、\ のあとに来ると sh と cmd.exe で読み方が分かれる文字。
const escapedSpecial = " \t\"'`$&|;<>()^%!\\\n\r"

// singleSpecial は、'…' の中にあると cmd.exe で意味を持つ文字(cmd.exe では ' が引用符にならない)。
const singleSpecial = "&|;<>\"^%!()\n\r"

func (s *splitter) run(line string) {
	rs := []rune(line)
	for i := 0; i < len(rs); i++ {
		r := rs[i]
		next := rune(0)
		if i+1 < len(rs) {
			next = rs[i+1]
		}
		switch r {
		case '%':
			s.percent++
		case '!':
			s.bang++
		}
		switch r {
		case '"':
			i = s.double(rs, i)
		case '\'':
			i = s.single(rs, i)
		case ' ', '\t', '\r':
			s.endWord()
		case '\n', ';':
			s.endSegment()
		case '&', '|':
			if next == r {
				i++ // && と ||
			}
			s.endSegment()
		case '<', '>':
			s.askFor("リダイレクト(> や <)があります")
			s.add(r)
		case '`':
			s.askFor("コマンドの置き換え(`)があります")
			s.add(r)
		case '$':
			s.askFor("変数かコマンドの置き換え($)があります")
			s.add(r)
		case '^':
			s.askFor("cmd.exe のエスケープ(^)があります")
			s.add(r)
		case '(', ')':
			s.askFor("かっこ(まとめて動かす・サブシェル)があります")
			s.add(r)
		case '\\':
			if next == 0 || strings.ContainsRune(escapedSpecial, next) {
				s.askFor("\\ のあとに記号か空白があります(sh と cmd.exe で読み方が違います)")
			}
			s.add(r)
		default:
			s.add(r)
		}
	}
	if s.percent >= 2 {
		s.askFor("cmd.exe の変数(%…%)かもしれないものがあります")
	}
	if s.bang >= 2 {
		s.askFor("cmd.exe の変数(!…!)かもしれないものがあります")
	}
}

// double は "…" を読み、閉じた " の位置を返す。中の区切りは普通の文字(どちらのシェルでも)。
// sh は中でも $ と ` を展開し、\ でエスケープするので、それがあれば聞く。
func (s *splitter) double(rs []rune, start int) int {
	s.add('"')
	for i := start + 1; i < len(rs); i++ {
		r := rs[i]
		switch r {
		case '"':
			s.add(r)
			return i
		case '$', '`':
			s.askFor("\"…\" の中に変数かコマンドの置き換えがあります")
		case '\\':
			if i+1 < len(rs) && strings.ContainsRune("\"\\$`\n", rs[i+1]) {
				s.askFor("\"…\" の中に \\ のエスケープがあります(sh と cmd.exe で読み方が違います)")
			}
		case '\n', '\r':
			s.askFor("\"…\" の中に改行があります(sh と cmd.exe で読み方が違います)")
		case '%':
			s.percent++
		case '!':
			s.bang++
		}
		s.add(r)
	}
	s.broken = true
	return len(rs)
}

// single は '…' を読み、閉じた ' の位置を返す。sh では中身はそのままだが、cmd.exe では ' は普通の文字なので、
// 中に cmd.exe で意味を持つ文字があれば読み方が分かれる(聞く)。
func (s *splitter) single(rs []rune, start int) int {
	s.add('\'')
	for i := start + 1; i < len(rs); i++ {
		r := rs[i]
		if r == '\'' {
			s.add(r)
			return i
		}
		if strings.ContainsRune(singleSpecial, r) {
			s.askFor("'…' の中に cmd.exe で意味のある記号があります(cmd.exe では ' は引用符になりません)")
		}
		switch r {
		case '%':
			s.percent++
		case '!':
			s.bang++
		}
		s.add(r)
	}
	s.broken = true
	return len(rs)
}

func (s *splitter) result() CommandParts {
	if s.broken {
		return CommandParts{Ask: "引用符が閉じていません"}
	}
	s.endSegment()
	if len(s.segs) == 0 {
		return CommandParts{Ask: "コマンドが空です"}
	}
	if s.empty {
		s.askFor("区切り(&& など)の前か後ろが空です")
	}
	return CommandParts{Segments: s.segs, Ask: s.ask}
}

// CommandHead は、区切った1つのコマンドの頭:プログラムの名前と、次の語(- で始まらなければ)の最大2語。
// go test ./... → go test、git status -s → git status、ls -la → ls、npm run build → npm run。
// プログラムの名前は書かれたままの文字で比べる(C:\Go\bin\go.exe test は go test とは別の頭。読み替えない)。
func CommandHead(words []string) string {
	if len(words) == 0 {
		return ""
	}
	if len(words) > 1 && !strings.HasPrefix(words[1], "-") {
		return words[0] + " " + words[1]
	}
	return words[0]
}

// CommandRule は、頭 head を許可の文字列にする(go test → `go test *`。* は「頭だけ」も含む)。
// 形は Claude Code の `Bash(go test *)` の中身に合わせ、のちの利用者への制限のパターンでも使えるようにしておく。
func CommandRule(head string) string {
	return head + " *"
}

// RuleHead は、許可の文字列 rule の頭(`go test *` → go test)。`go test:*`(Claude Code の古い書き方)も同じ意味で読む。
// 形が違う(* で終わらない・頭が空)なら false。
func RuleHead(rule string) (string, bool) {
	rule = strings.TrimSpace(rule)
	var head string
	switch {
	case strings.HasSuffix(rule, ":*"):
		head = strings.TrimSuffix(rule, ":*")
	case rule == "*":
		return "", false
	case strings.HasSuffix(rule, " *"):
		head = strings.TrimSuffix(rule, " *")
	default:
		return "", false
	}
	head = strings.Join(strings.Fields(head), " ")
	if head == "" {
		return "", false
	}
	return head, true
}

// NormalizeRule は、許可の文字列を中で持つ形(`go test *`)にそろえる。読めなければエラー。
func NormalizeRule(rule string) (string, error) {
	head, ok := RuleHead(rule)
	if !ok {
		return "", fmt.Errorf("コマンドの許可 %q は「go test *」の形で書いてください", rule)
	}
	return CommandRule(head), nil
}

// RuleMatches は、区切った1つのコマンド words が、許可の文字列 rule に当たるか(rule の頭の語が、words の先頭の語と同じ)。
// 語は書かれたままの文字で比べ、大文字と小文字も区別する(GO TEST は別の頭。聞かれるだけで、危なくはないため)。
func RuleMatches(rule string, words []string) bool {
	head, ok := RuleHead(rule)
	if !ok {
		return false
	}
	want := strings.Fields(head)
	return len(words) >= len(want) && slices.Equal(words[:len(want)], want)
}
