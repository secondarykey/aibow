package cli

import (
	"bytes"
	"io"
	"testing"
)

// 標準入力が端末のままで依頼の文が無ければ、待たずに引数の誤りで終わる(標準入力は読まない)
func TestPromptFromTerminal(t *testing.T) {
	r := &spyReader{}
	a, _ := Parse([]string{"-p"})
	if _, err := readPrompt(a, Env{Stdin: r, StdinTerminal: true}); !IsUsage(err) || r.read {
		t.Errorf("err=%v read=%v", err, r.read)
	}
	// -p <文> があれば、端末でも標準入力は見ない
	a, _ = Parse([]string{"-p", "こんにちは"})
	if text, err := readPrompt(a, Env{Stdin: r, StdinTerminal: true}); err != nil || text != "こんにちは" || r.read {
		t.Errorf("%q %v", text, err)
	}
}

// 引数が何も無く、端末から起動したときは、使い方を標準エラーに出して 2 で終わる
func TestRunNoArgsOnTerminal(t *testing.T) {
	a, _ := Parse(nil)
	var out, errb bytes.Buffer
	code := Run(t.Context(), a, Env{Stdin: &spyReader{}, Stdout: &out, Stderr: &errb, StdinTerminal: true})
	if code != ExitUsage || out.Len() != 0 || !bytes.Contains(errb.Bytes(), []byte("使い方: aibow-cli")) {
		t.Errorf("code=%d out=%q err=%q", code, out.String(), errb.String())
	}
}

// mintty(Git Bash)の端末のパイプの名前
func TestPtyPipeName(t *testing.T) {
	for name, want := range map[string]bool{
		`\msys-1888ae32e00d56aa-pty0-from-master`:   true,
		`\cygwin-e022582115c10879-pty3-to-master`:   true,
		`\msys-1888ae32e00d56aa-pty0-to-master-nat`: false,
		`\Device\NamedPipe\something`:               false,
	} {
		if got := isPtyPipeName(name); got != want {
			t.Errorf("%s: %v", name, got)
		}
	}
}

type spyReader struct{ read bool }

func (s *spyReader) Read([]byte) (int, error) {
	s.read = true
	return 0, io.EOF
}
