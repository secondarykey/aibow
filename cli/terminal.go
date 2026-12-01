package cli

import (
	"os"
	"strings"
)

// IsTerminal は、f が端末のままか(パイプやファイルでつないでいない)。
//
// Windows のコンソール(PowerShell・コマンドプロンプト)と Linux・macOS の端末は、キャラクターデバイスに見える。
// /dev/null(Windows の NUL)もキャラクターデバイスなので true になるが、そこから依頼の文は来ないので、端末と同じ扱いでよい。
// Git Bash(mintty)の端末はキャラクターデバイスではなく、名前の付いたパイプに見えるので、名前で見分ける(minttyPipe)。
func IsTerminal(f *os.File) bool {
	st, err := f.Stat()
	if err != nil {
		return false
	}
	if st.Mode()&os.ModeCharDevice != 0 {
		return true
	}
	return st.Mode()&os.ModeNamedPipe != 0 && minttyPipe(f)
}

// isPtyPipeName は、パイプの名前が mintty(MSYS2・Cygwin)の端末のものか。
func isPtyPipeName(name string) bool {
	if !strings.HasPrefix(name, `\msys-`) && !strings.HasPrefix(name, `\cygwin-`) {
		return false
	}
	return strings.Contains(name, "-pty") && (strings.HasSuffix(name, "-from-master") || strings.HasSuffix(name, "-to-master"))
}
