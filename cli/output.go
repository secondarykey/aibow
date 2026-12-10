package cli

// output.go: 出力の形(--output-format)と終了コード(決定事項 10・11)。
//
//	text        : 最後の返事の答えだけ。思考は書かない
//	json        : 終わったときに1つの JSON(Result)
//	stream-json : ChatEvent を1行1つの JSON で、届いた順に。prompt(モデルに渡した文字列)は長いので出さない
//
// どの形でも、エラーは標準エラーに1行書き、終了コード 1 で終わる(json は is_error と error も入れて書く)。

import (
	"encoding/json"
	"io"
	"strings"

	"github.com/secondarykey/aibow"
)

// Result は --output-format json の中身。
type Result struct {
	Type    string `json:"type"` // いつも "result"(stream-json の行と見分けやすく、claude の形にも寄せる)
	IsError bool   `json:"is_error"`
	// Result は最後の返事の答え
	Result string `json:"result"`
	// ConversationID は aibow-server に残した会話の ID(--resume に渡す)。--no-save なら空
	ConversationID string     `json:"conversation_id"`
	Model          string     `json:"model"` // 返事を書いたモデル
	Usage          TokenUsage `json:"usage"`
	// ToolCalls は、この依頼で実行したツールの呼び出しの回数
	ToolCalls int `json:"tool_calls"`
	// StopReason は最後の返事が止まった理由(eos / length / context / cancel / stop)
	StopReason string `json:"stop_reason"`
	Error      string `json:"error,omitempty"`
}

// TokenUsage は、この依頼で使ったトークン数(返事ごとの合計)。
type TokenUsage struct {
	PromptTokens int `json:"prompt_tokens"` // モデルに渡した文字列のトークン数
	ReusedTokens int `json:"reused_tokens"` // そのうち KV キャッシュを使い回せた数
	GenTokens    int `json:"gen_tokens"`    // 書いたトークン数(思考 + 答え)
}

// output は、届いたイベントから結果を組み立て、形に合わせて書く。
type output struct {
	format string
	w      io.Writer
	enc    *json.Encoder
	result Result
	last   *aibow.StoredMessage
	errs   []string
}

func newOutput(a Args, w io.Writer) *output {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	return &output{format: a.OutputFormat, w: w, enc: enc, result: Result{Type: "result"}}
}

// event は、送信の途中経過を1つ受け取る。
func (o *output) event(ev aibow.ChatEvent) {
	switch ev.Type {
	case "reply":
		if r := ev.Reply; r != nil && r.Stats != nil {
			o.result.Usage.PromptTokens += r.Stats.PromptTokens
			o.result.Usage.ReusedTokens += r.Stats.ReusedTokens
			o.result.Usage.GenTokens += r.Stats.GenTokens
		}
	case "tool_start":
		o.result.ToolCalls++
	case "error":
		o.errs = append(o.errs, ev.Error)
	case "done":
		o.last = ev.Reply
	}
	// 実行中のツールの出力(tool_output)は、claude -p の形にそろえて出さない(様子の行として標準エラーにだけ出す。0077 の決定事項 12)
	if o.format == FormatStream && ev.Type != "prompt" && ev.Type != "tool_output" {
		o.enc.Encode(ev)
	}
}

// finish は、最後の結果を書いて終了コードを返す。
func (o *output) finish(env Env) int {
	r := &o.result
	if o.last != nil {
		r.Result, r.Model = o.last.Content, o.last.Model
		if s := o.last.Stats; s != nil {
			r.StopReason = s.StopReason
			if s.NoAnswer && len(o.errs) == 0 {
				// 答えが出ないまま終わった(Content は理由の文)。答えを書けていないので、エラーとして終える
				o.errs = append(o.errs, "答えが出ないまま終わりました: "+o.last.Content)
			}
		}
	} else if len(o.errs) == 0 {
		o.errs = append(o.errs, "返事がありません")
	}
	if len(o.errs) > 0 {
		r.IsError, r.Error = true, oneLine(strings.Join(o.errs, " / "))
	}
	switch o.format {
	case FormatText:
		if !r.IsError {
			io.WriteString(o.w, r.Result)
			if !strings.HasSuffix(r.Result, "\n") {
				io.WriteString(o.w, "\n")
			}
		}
	case FormatJSON, FormatStream:
		o.enc.Encode(r) // stream-json も最後に結果の行を1つ書く(読む側が最後の1行だけで済むように)
	}
	if r.IsError {
		env.errorf("%s", r.Error)
		return ExitError
	}
	return ExitOK
}
