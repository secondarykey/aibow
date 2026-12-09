package cli

import (
	"bytes"
	"testing"

	"github.com/secondarykey/aibow"
	"github.com/secondarykey/aibow/format"
)

// ツールの実行中の出力は、改行がそろった行ごとに字下げして標準エラーに出す。CR は行の描き直しとして、最後に描いた形だけを出す。
// 標準エラーが端末でなければ出さない(0077 の決定事項 5)
func TestProgressToolOutput(t *testing.T) {
	var b bytes.Buffer
	p := &progress{w: &b}
	tc := format.ToolCall{}
	tc.Name = "run_command"
	p.event(aibow.ChatEvent{Type: "tool_start", ToolCall: &tc})
	for _, s := range []string{"ok  pkg/a\n=== RUN Te", "stB\n 10%\r 50%\r100%\nhalf"} {
		p.event(aibow.ChatEvent{Type: "tool_output", Text: s})
	}
	p.event(aibow.ChatEvent{Type: "tool_result"})
	want := "ツール run_command を実行しています…\n    ok  pkg/a\n    === RUN TestB\n    100%\n"
	if b.String() != want {
		t.Errorf("出力:\n%q\nwant\n%q", b.String(), want)
	}

	quiet := &progress{}
	quiet.event(aibow.ChatEvent{Type: "tool_output", Text: "x\n"})
	if quiet.part != "" {
		t.Error("端末でないときは、ためもしない")
	}
}

// stream-json には tool_output を出さない(claude -p の形にそろえる。0077 の決定事項 12)
func TestStreamJSONSkipsToolOutput(t *testing.T) {
	var b bytes.Buffer
	o := newOutput(Args{OutputFormat: FormatStream}, &b)
	o.event(aibow.ChatEvent{Type: "tool_output", Text: "x\n"})
	if b.Len() != 0 {
		t.Errorf("出力: %q", b.String())
	}
	o.event(aibow.ChatEvent{Type: "tool_start"})
	if b.Len() == 0 {
		t.Error("ほかのイベントは今までどおり出す")
	}
}
