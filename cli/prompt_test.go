package cli

import (
	"bytes"
	"io"
	"strings"
	"testing"
	"time"
)

// 標準入力が端末のままで依頼の文が無ければ、待たずに引数の誤りで終わる(読まない)
func TestPromptFromTerminal(t *testing.T) {
	r := &blockReader{ch: make(chan string)}
	var errb bytes.Buffer
	a, _ := Parse([]string{"-p"})
	_, err := readPrompt(a, Env{Stdin: r, Stderr: &errb, StdinTerminal: true})
	if !IsUsage(err) || r.read {
		t.Errorf("err=%v read=%v", err, r.read)
	}
	// -p <文> があれば、端末でも標準入力は見ない
	a, _ = Parse([]string{"-p", "こんにちは"})
	if text, err := readPrompt(a, Env{Stdin: r, StdinTerminal: true}); err != nil || text != "こんにちは" || r.read {
		t.Errorf("%q %v", text, err)
	}
}

// 標準入力からしばらく何も届かなければ、待っていることを標準エラーに1行出す。すぐ届けば出さない
func TestPromptWaitHint(t *testing.T) {
	old := stdinHintAfter
	stdinHintAfter = 20 * time.Millisecond
	defer func() { stdinHintAfter = old }()
	a, _ := Parse([]string{"-p"})

	r := &blockReader{ch: make(chan string)}
	go func() {
		time.Sleep(100 * time.Millisecond)
		r.ch <- "遅い依頼"
		close(r.ch)
	}()
	var errb bytes.Buffer
	text, err := readPrompt(a, Env{Stdin: r, Stderr: &errb})
	if err != nil || text != "遅い依頼" || !strings.Contains(errb.String(), "待っています") || strings.Count(errb.String(), "\n") != 1 {
		t.Errorf("%q %v stderr=%q", text, err, errb.String())
	}

	errb.Reset()
	text, err = readPrompt(a, Env{Stdin: strings.NewReader("すぐの依頼"), Stderr: &errb})
	time.Sleep(50 * time.Millisecond) // 知らせが遅れて出ないことも見る
	if err != nil || text != "すぐの依頼" || errb.Len() != 0 {
		t.Errorf("%q %v stderr=%q", text, err, errb.String())
	}
}

// blockReader は、ch に文が来るまで Read で待つ標準入力の代わり(閉じたら終わり)。
type blockReader struct {
	ch   chan string
	read bool
	rest string
}

func (b *blockReader) Read(p []byte) (int, error) {
	b.read = true
	if b.rest == "" {
		s, ok := <-b.ch
		if !ok {
			return 0, io.EOF
		}
		b.rest = s
	}
	n := copy(p, b.rest)
	b.rest = b.rest[n:]
	return n, nil
}
