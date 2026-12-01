package cli

// prompt.go: 依頼の文を読む(決定事項 6)。-p <文> が無ければ標準入力から読む。
//
// 標準入力を読んでいる間は画面に何も出ないので、端末から起動したときに止まったように見える(2026-12-01、ユーザーの報告)。
// そこで次の2つをする:
//
//   - 標準入力が端末のまま(パイプやファイルでつないでいない)なら、待たずに引数の誤りで終える(Claude Code の -p と同じ)
//   - 端末かを見分けられないとき(Git Bash の mintty は端末をパイプとして渡す)のために、しばらく何も届かなければ、
//     待っていることを標準エラーに1行出す。パイプやファイルならすぐ届くので出ない。標準出力には書かない(答えに混ざらないように)

import (
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"
)

// stdinHintAfter は、標準入力から何も届かないときに、待っていることを知らせるまでの時間(テストで縮める)
var stdinHintAfter = time.Second

const noPrompt = "依頼の文がありません(-p <文> で渡すか、パイプやファイルで標準入力に流してください)"

// readPrompt は依頼の文。標準入力から読むときは最後まで読む。空ならエラー。
func readPrompt(a Args, env Env) (string, error) {
	text := a.Prompt
	if a.PromptStdin {
		if env.Stdin == nil || env.StdinTerminal {
			return "", usagef("%s", noPrompt)
		}
		data, err := readStdin(env.Stdin, env.Stderr)
		if err != nil {
			return "", fmt.Errorf("標準入力を読めません: %w", err)
		}
		text = string(data)
	}
	if strings.TrimSpace(text) == "" {
		return "", usagef("%s", noPrompt)
	}
	return text, nil
}

// readStdin は r を最後まで読む。stdinHintAfter のあいだ何も届かなければ、待っていることを stderr に1行書く。
func readStdin(r io.Reader, stderr io.Writer) ([]byte, error) {
	var once sync.Once
	arrived := make(chan struct{})
	timer := time.AfterFunc(stdinHintAfter, func() {
		select {
		case <-arrived:
		default:
			fmt.Fprintln(stderr, "aibow-cli: 標準入力から依頼の文を待っています(打ち終えたら Ctrl+D で送ります。PowerShell・コマンドプロンプトでは Ctrl+Z → Enter)")
		}
	})
	defer timer.Stop()
	return io.ReadAll(&firstRead{r: r, done: func() { once.Do(func() { close(arrived) }) }})
}

// firstRead は、最初に何か届いた(か、終わった)ときに done を呼ぶ Reader。
type firstRead struct {
	r    io.Reader
	done func()
}

func (f *firstRead) Read(p []byte) (int, error) {
	n, err := f.r.Read(p)
	if n > 0 || err != nil {
		f.done()
	}
	return n, err
}

// IsTerminal は、f が端末のままか(パイプやファイルではない)。Windows のコンソールもキャラクターデバイスに見える。
// /dev/null(Windows の NUL)もキャラクターデバイスなので true になるが、どちらにしても依頼の文は無いので、同じく引数の誤りで終わる。
// Git Bash(mintty)の端末はパイプに見えるので false になる(そのときは readStdin の知らせで分かるようにする)。
func IsTerminal(f *os.File) bool {
	st, err := f.Stat()
	return err == nil && st.Mode()&os.ModeCharDevice != 0
}
