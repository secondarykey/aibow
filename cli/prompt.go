package cli

// prompt.go: 依頼の文を読む(決定事項 6)。-p <文>(-p は省ける)が無ければ、標準入力から読む。
//
// 標準入力から読むのは、ほかのアプリやパイプ・ファイルから長い依頼を流し込むため。端末から起動して人が打ち込む使い方はしない
// (起動してから打ち込むものだと分からず、止まったように見えた。2026-12-01、ユーザーの報告)。
// なので標準入力が端末のまま(Git Bash の mintty も含む。terminal.go)なら、待たずに終える。

import (
	"fmt"
	"io"
	"strings"
)

const noPrompt = "依頼の文がありません(-p <文> で渡すか、パイプやファイルで標準入力に流してください)"

// readPrompt は依頼の文。標準入力から読むときは最後まで読む。空ならエラー。
func readPrompt(a Args, env Env) (string, error) {
	text := a.Prompt
	if a.PromptStdin {
		if env.Stdin == nil || env.StdinTerminal {
			return "", usagef("%s", noPrompt)
		}
		data, err := io.ReadAll(env.Stdin)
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
