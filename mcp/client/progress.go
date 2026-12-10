package client

// progress.go: MCP の進み具合の通知(notifications/progress)を受けて、ツールの実行中の出力の書き先に渡す部分(0077)。
//
//	会話の仕組み ── ctx に書き先(tool.WithOutput)──→ remoteTool.call
//	  札(progressToken)を作って書き先を覚え、tools/call の _meta に付ける ──→ サーバー
//	  サーバー ── notifications/progress(同じ札・message)──→ ProgressNotificationHandler ── 札で書き先を引く ──→ 書き先
//	  結果が届いたら札を捨てる(遅れて届いた通知は、引けないので捨てる)
//
// 通知はリクエストとは別に届き、SDK は受けた通知を ctx でなく札だけで渡してくるので、札 → 書き先の表を持つ。
// 札はこのプロセスの中で重ならないよう、1つの数を数え上げる(サーバーが違っても、表は1つで足りる)。

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/secondarykey/aibow/tool"
)

// progressTable は、札 → 書き先の表。
type progressTable struct {
	next    atomic.Int64
	writers sync.Map // string → func(string)
}

var progress progressTable

// track は、ctx に出力の書き先があれば、札を作って params に付け、書き先を覚える。返す関数で札を捨てる。
// 書き先が無ければ札を付けない(サーバーに通知を送らせない。今までどおり)。
func (p *progressTable) track(ctx context.Context, params *mcp.CallToolParams) (untrack func()) {
	w := tool.OutputOf(ctx)
	if w == nil {
		return func() {}
	}
	// 札は文字列にする(数でもよいが、JSON で届き直すと float64 になり、表を引くときの型がずれるため)
	token := fmt.Sprintf("aibow-%d", p.next.Add(1))
	p.writers.Store(token, w)
	params.SetProgressToken(token)
	return func() { p.writers.Delete(token) }
}

// handle は、届いた進み具合の通知を、札で引いた書き先に渡す(ClientOptions.ProgressNotificationHandler)。
// 文(message)の無い、数だけの通知は渡さない(数の見せ方は今回は作らない。0077 の決定事項 3)。
func (p *progressTable) handle(_ context.Context, req *mcp.ProgressNotificationClientRequest) {
	if req.Params == nil || req.Params.Message == "" {
		return
	}
	token, ok := req.Params.ProgressToken.(string)
	if !ok {
		return
	}
	if w, ok := p.writers.Load(token); ok {
		w.(func(string))(req.Params.Message)
	}
}
