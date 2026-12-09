package server

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/secondarykey/aibow/tool"
)

// talkTool は、実行中の出力の書き先(tool.OutputOf)に2回書いてから返すテスト用のツール。
type talkTool struct{}

func (talkTool) Def() tool.Def {
	return tool.Def{Name: "talk", Description: "Talk.", Parameters: json.RawMessage(`{"type": "object", "properties": {}}`)}
}

func (talkTool) Run(ctx context.Context, _ tool.Args) (string, error) {
	if w := tool.OutputOf(ctx); w != nil {
		w("one\n")
		w("two\n")
	}
	return "done", nil
}

// クライアントが progressToken を付けてきたら、ツールの途中の出力を進み具合の通知で送る。付けてこなければ送らない(0077 の完了の条件 5)
func TestProgressNotifications(t *testing.T) {
	var mu sync.Mutex
	var got []*mcp.ProgressNotificationParams
	ctx := context.Background()
	ct, st := mcp.NewInMemoryTransports()
	ss, err := New(Options{Custom: []tool.Tool{talkTool{}}}).Connect(ctx, st, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ss.Close() })
	c := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "v0"}, &mcp.ClientOptions{
		ProgressNotificationHandler: func(_ context.Context, req *mcp.ProgressNotificationClientRequest) {
			mu.Lock()
			defer mu.Unlock()
			got = append(got, req.Params)
		},
	})
	cs, err := c.Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cs.Close() })
	count := func() int { mu.Lock(); defer mu.Unlock(); return len(got) }

	// 札なし: 通知は来ない
	if text, isErr := call(t, cs, "talk", nil); text != "done" || isErr {
		t.Fatalf("札なし: %q %v", text, isErr)
	}
	time.Sleep(50 * time.Millisecond)
	if n := count(); n != 0 {
		t.Fatalf("札が無いのに通知が来た: %d 件", n)
	}

	// 札あり: 同じ札で、文と増えていくバイト数が届く。結果は変わらない
	params := &mcp.CallToolParams{Name: "talk"}
	params.SetProgressToken("p1")
	res, err := cs.CallTool(ctx, params)
	if err != nil || res.IsError {
		t.Fatalf("札あり: %+v %v", res, err)
	}
	for deadline := time.Now().Add(5 * time.Second); count() < 2 && time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
	}
	mu.Lock()
	defer mu.Unlock()
	if len(got) != 2 {
		t.Fatalf("通知: %d 件", len(got))
	}
	for i, want := range []struct {
		msg      string
		progress float64
	}{{"one\n", 4}, {"two\n", 8}} {
		p := got[i]
		if p.ProgressToken != "p1" || p.Message != want.msg || p.Progress != want.progress || p.Total != 0 {
			t.Errorf("%d 件目: %+v", i+1, p)
		}
	}
}
