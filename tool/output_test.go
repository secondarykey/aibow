package tool

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"
)

// takeOf は、出力を足して、1回分を取り出す(間隔を待たずに take を呼ぶ)。
func takeOf(l *liveOutput, parts ...string) string {
	for _, p := range parts {
		l.add([]byte(p))
	}
	return l.take()
}

func TestLiveOutputTake(t *testing.T) {
	l := &liveOutput{}

	// CRLF は LF に。単独の CR(同じ行を描き直す)はそのまま
	if got := takeOf(l, "a\r\nb\rc\n"); got != "a\nb\rc\n" {
		t.Errorf("改行: %q", got)
	}
	// 末尾の CR は、次に LF が来るかもしれないので次の回に回す(CR だけが届かないように)
	if got := takeOf(l, "x\r"); got != "x" {
		t.Errorf("末尾の CR: %q", got)
	}
	if got := takeOf(l, "\ny"); got != "\ny" {
		t.Errorf("回した CR のあと: %q", got)
	}
	// 日本語の途中で切れたバイトは次の回に回す
	b := []byte("あい")
	if got := takeOf(l, string(b[:4])); got != "あ" {
		t.Errorf("切れた文字: %q", got)
	}
	if got := takeOf(l, string(b[4:])); got != "い" {
		t.Errorf("回した文字のあと: %q", got)
	}
	// UTF-8 でないバイトは置き換える(切れた文字とは違い、回さない)
	if got := takeOf(l, "a\xffb"); got != "a?b" {
		t.Errorf("UTF-8 でない: %q", got)
	}
	// 何も無ければ空(書き先を呼ばない)
	if got := l.take(); got != "" {
		t.Errorf("空: %q", got)
	}
}

func TestLiveOutputMax(t *testing.T) {
	l := &liveOutput{}
	// liveMax を超えたら前を捨てて末尾を渡す。先頭の途中で切れた文字は落とす
	long := strings.Repeat("あ", liveMax) + "end"
	got := takeOf(l, long)
	if len(got) > liveMax || !strings.HasSuffix(got, "あend") || strings.Contains(got, "?") {
		t.Errorf("上限: %d バイト・末尾 %q・置き換え %v", len(got), got[len(got)-8:], strings.Contains(got, "?"))
	}
	// 何回にも分けて足しても、ためるのは末尾だけ
	for range 100 {
		l.add([]byte(strings.Repeat("x", 1000)))
	}
	if n := len(l.pending); n > 2*liveMax {
		t.Errorf("ためた量: %d", n)
	}
	if got := l.take(); len(got) != liveMax {
		t.Errorf("分けて足したときの上限: %d", len(got))
	}
}

// TestLiveOutputInterval は、間隔ごとにまとめて渡し、閉じたあとは渡さないことを確かめる。
func TestLiveOutputInterval(t *testing.T) {
	var mu sync.Mutex
	var got []string
	l := newLiveOutput(func(s string) {
		mu.Lock()
		defer mu.Unlock()
		got = append(got, s)
	}, 20*time.Millisecond)
	for i := range 5 {
		l.add([]byte{'a' + byte(i)}) // 間隔より短い間に足したものは、1回にまとまる
	}
	waitFor(t, func() bool { mu.Lock(); defer mu.Unlock(); return len(got) > 0 })
	l.add([]byte("rest"))
	l.close() // 残りは渡さない(すぐに結果が届くため)
	time.Sleep(50 * time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	if len(got) != 1 || got[0] != "abcde" {
		t.Errorf("渡した回: %q", got)
	}
	if newLiveOutput(nil, time.Millisecond) != nil {
		t.Error("書き先が無いのに係を作った")
	}
}

func waitFor(t *testing.T, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatal("待ちきれませんでした")
}

// TestRunCommandOutput は、run_command が実行中の出力を ctx の書き先に渡し、モデルに渡す結果は変わらないことを確かめる。
func TestRunCommandOutput(t *testing.T) {
	tl := cmdIn(workDir(t, nil))
	var mu sync.Mutex
	var got strings.Builder
	ctx := WithOutput(context.Background(), func(s string) {
		mu.Lock()
		defer mu.Unlock()
		got.WriteString(s)
	})
	// 最初の行を出してから、間隔(0.5 秒)より長く待って終わる。待つ間に最初の行が届く
	wait := byOS("ping -n 3 127.0.0.1 > NUL", "sleep 2")
	res, err := tl.Run(ctx, Args{"command": "echo first&& " + wait + " && echo second"})
	if err != nil || !strings.Contains(res, "first") || !strings.Contains(res, "second") || !strings.HasSuffix(res, "(終了コード 0)") {
		t.Fatalf("結果: %q, %v", res, err)
	}
	mu.Lock()
	defer mu.Unlock()
	if s := got.String(); !strings.Contains(s, "first") || strings.Contains(s, "\r\n") {
		t.Errorf("途中の出力: %q", s)
	}
}
