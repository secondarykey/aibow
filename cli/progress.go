package cli

// progress.go: 返事を待っている間の様子を、標準エラーに1行ずつ出す(2026-12-01、ユーザーの報告:返事待ちかどうかが分からない)。
//
// 出すのは標準エラーが端末のときだけ(人が見ているとき)。ほかのアプリから呼ぶとき(標準エラーをパイプで受ける)は出さず、
// 今までどおりエラーの1行だけにする。標準出力には書かない(答え・JSON に混ざらないように)。
// 生成の断片ごとには出さず、段が変わったとき(考え始めた・答えを書き始めた・ツールを実行した)にだけ出す。
// ツールの実行中の出力(tool_output。go test の出力など。0077)は、行がそろったところで字下げして出す。

import (
	"fmt"
	"io"
	"strings"

	"github.com/secondarykey/aibow"
)

type progress struct {
	w     io.Writer // nil なら出さない
	phase string    // 今の段(thinking / content。同じ段を2回出さない)
	part  string    // ツールの実行中の出力の、まだ改行が来ていない行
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
		p.part = ""
	case "tool_output":
		p.output(ev.Text)
	case "tool_result":
		p.part = "" // 改行の来なかった最後の行は出さない(結果はモデルに渡り、答えに書かれる)
	}
}

// output は、ツールの実行中の出力を、改行がそろった行ごとに字下げして出す。
// 単独の CR(進み具合の棒を同じ行に描き直すコマンド)は「その行を描き直す」と読み、最後に描いた形だけを出す(0077 の決定事項 9)。
func (p *progress) output(text string) {
	if p.w == nil {
		return
	}
	lines := strings.Split(p.part+text, "\n")
	p.part = lines[len(lines)-1]
	for _, line := range lines[:len(lines)-1] {
		if i := strings.LastIndex(line, "\r"); i >= 0 {
			line = line[i+1:]
		}
		p.line("    %s", line)
	}
}

func (p *progress) enter(phase, text string) {
	if p.phase == phase {
		return
	}
	p.phase = phase
	p.line("%s", text)
}
