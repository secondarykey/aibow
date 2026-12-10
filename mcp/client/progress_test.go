package client

import (
	"context"
	"encoding/json"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/secondarykey/aibow/log"
	"github.com/secondarykey/aibow/tool"
)

// collector は、出力の書き先に届いた文を集める。
type collector struct {
	mu    sync.Mutex
	parts []string
}

func (c *collector) write(s string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.parts = append(c.parts, s)
}

func (c *collector) text() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return strings.Join(c.parts, "")
}

// ほかの MCP のサーバーが送ってくる進み具合の通知も、文(message)があれば書き先に渡す。数だけの通知は渡さない。
// 札は、書き先があるときだけ付ける(0077 の決定事項 3)
func TestProgressFromServer(t *testing.T) {
	received := make(chan struct{}) // クライアントが2つ目の文を受け取ったら閉じる(サーバーはそれまで結果を返さない)
	var tokens []any
	s := mcp.NewServer(&mcp.Implementation{Name: "progress-server", Version: "0.1"}, nil)
	s.AddTool(&mcp.Tool{Name: "work", InputSchema: json.RawMessage(`{"type": "object"}`)}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		token := req.Params.GetProgressToken()
		tokens = append(tokens, token)
		if token != nil {
			for i, msg := range []string{"step 1", "", "step 2"} {
				req.Session.NotifyProgress(ctx, &mcp.ProgressNotificationParams{ProgressToken: token, Message: msg, Progress: float64(i + 1), Total: 3})
			}
			select {
			case <-received:
			case <-time.After(5 * time.Second):
			}
		}
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "ok"}}}, nil
	})
	ctx := context.Background()
	ct, st := mcp.NewInMemoryTransports()
	ss, err := s.Connect(ctx, st, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ss.Close() })
	session, err := newClient("test").Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { session.Close() })
	rt, err := newRemoteTool("p", time.Minute, session, &mcp.Tool{Name: "work"}, nil, context.Background())
	if err != nil {
		t.Fatal(err)
	}

	// 書き先が無ければ札を付けない
	if got, err := rt.Run(ctx, nil); err != nil || got != "ok" {
		t.Fatalf("書き先なし: %q %v", got, err)
	}
	var c collector
	var once sync.Once
	wctx := tool.WithOutput(ctx, func(s string) {
		c.write(s)
		if strings.Contains(c.text(), "step 2") {
			once.Do(func() { close(received) })
		}
	})
	if got, err := rt.Run(wctx, nil); err != nil || got != "ok" {
		t.Fatalf("書き先あり: %q %v", got, err)
	}
	if got := c.text(); got != "step 1step 2" {
		t.Errorf("届いた文: %q", got)
	}
	if len(tokens) != 2 || tokens[0] != nil || tokens[1] == nil {
		t.Errorf("札: %v", tokens)
	}
	empty := true
	progress.writers.Range(func(any, any) bool { empty = false; return false })
	if !empty {
		t.Error("終わった呼び出しの札が残っている")
	}
}

// aibow の中のサーバー越しの run_command も、実行中の出力が書き先に届く。進み具合の通知は Info のログに並べない(0077 の完了の条件 6・7)
func TestLocalRunCommandOutput(t *testing.T) {
	l := captureLogs(t)
	lc := NewLocal(Options{Version: "test"})
	t.Cleanup(lc.Close)
	tools := lc.Tools(tool.Single(t.TempDir()))
	rc := tool.Find(tools, "run_command").(tool.Interactive)

	var c collector
	ctx := tool.WithOutput(context.Background(), c.write)
	wait := "sleep 2"
	if runtime.GOOS == "windows" {
		wait = "ping -n 3 127.0.0.1 > NUL"
	}
	approve := func(context.Context, tool.Preview) (tool.Answer, error) { return tool.Answer{Approved: true}, nil }
	got, err := rc.RunInteractive(ctx, tool.Args{"command": "echo first&& " + wait + " && echo second"}, approve)
	if err != nil || !strings.Contains(got, "second") || !strings.HasSuffix(got, "(終了コード 0)") {
		t.Fatalf("結果: %q %v", got, err)
	}
	if !strings.Contains(c.text(), "first") {
		t.Errorf("途中の出力: %q", c.text())
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	debug := false
	for i, line := range l.lines {
		if strings.Contains(line, "notifications/progress") {
			if l.levels[i] != log.LevelDebug {
				t.Errorf("進み具合の通知の行が Debug でない: %q", line)
			}
			debug = true
		}
	}
	if !debug {
		t.Error("進み具合の通知の行が Debug に無い")
	}
}
