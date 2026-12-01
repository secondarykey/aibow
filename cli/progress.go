package cli

// progress.go: 返事を待っている間の様子を、標準エラーに1行ずつ出す(2026-12-01、ユーザーの報告:返事待ちかどうかが分からない)。
//
// 出すのは標準エラーが端末のときだけ(人が見ているとき)。ほかのアプリから呼ぶとき(標準エラーをパイプで受ける)は出さず、
// 今までどおりエラーの1行だけにする。標準出力には書かない(答え・JSON に混ざらないように)。
// 生成の断片ごとには出さず、段が変わったとき(考え始めた・答えを書き始めた・ツールを実行した)にだけ出す。

import (
	"fmt"
	"io"

	"github.com/secondarykey/aibow"
)

type progress struct {
	w     io.Writer // nil なら出さない
	phase string    // 今の段(thinking / content。同じ段を2回出さない)
}

func newProgress(env Env) *progress {
	if !env.StderrTerminal {
		return &progress{}
	}
	return &progress{w: env.Stderr}
}

func (p *progress) line(format string, args ...any) {
	if p.w != nil {
		fmt.Fprintf(p.w, format+"\n", args...)
	}
}

// started は、送信を始めたとき。
func (p *progress) started(server string) {
	if server == "" {
		p.line("返事を待っています…")
		return
	}
	p.line("aibow-server(%s)に送りました。返事を待っています…", server)
}

// event は送信の途中経過を1つ受け取り、段が変わったら1行出す。
func (p *progress) event(ev aibow.ChatEvent) {
	switch ev.Type {
	case "model_loading":
		p.line("%s", ev.Text)
	case "summarizing":
		p.line("会話の上限に近いので、これまでの会話を要約しています…")
	case "thinking":
		p.enter("thinking", "考えています…")
	case "content":
		p.enter("content", "答えを書いています…")
	case "tool_start":
		if ev.ToolCall != nil {
			p.line("ツール %s を実行しています…", ev.ToolCall.Name)
		}
		p.phase = "" // ツールの結果のあとは、また考え始める
	}
}

func (p *progress) enter(phase, text string) {
	if p.phase == phase {
		return
	}
	p.phase = phase
	p.line("%s", text)
}
