package main

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/secondarykey/aibow/config"
)

// lib が無く、つなぐ先も無いときのエラーの文。信頼したつなぎ先があれば、llama.cpp ではなくログインを促す(まだログインしていないだけなので)
func TestLibMissingMessage(t *testing.T) {
	dir := t.TempDir()
	conn := filepath.Join(dir, "connection.json")
	t.Setenv("AIBOW_LIB", filepath.Join(dir, "lib"))
	t.Setenv("AIBOW_DB", filepath.Join(dir, "aibow.db"))
	t.Setenv("AIBOW_SETTINGS", filepath.Join(dir, "settings.json"))
	t.Setenv("AIBOW_CONNECTION", conn)
	t.Setenv("AIBOW_SERVER_URL", "")

	_, err := loadConfig(nil, nil)
	if err == nil || !strings.Contains(err.Error(), "llama.cpp のフォルダが見つかりません") {
		t.Fatalf("信頼したつなぎ先が無いとき: %v", err)
	}

	known := config.ConnectionFile{Known: &config.KnownServer{URL: "https://192.168.11.4:8089", Fingerprint: "AB:CD", User: "bob"}}
	if err := known.Save(conn); err != nil {
		t.Fatal(err)
	}
	_, err = loadConfig(nil, nil)
	// 戻すのは自分で選んだことなので、ログインを促さず、llama.cpp が要ることと「接続」の道を出す(0047 の決定事項 17)
	if err == nil || !strings.Contains(err.Error(), "llama.cpp のフォルダが見つかりません") ||
		!strings.Contains(err.Error(), "前に信頼した aibow-server(https://192.168.11.4:8089)を覚えています") || strings.Contains(err.Error(), "ログインしていません") {
		t.Fatalf("信頼したつなぎ先だけがあるとき: %v", err)
	}
}

// 起動の引数は環境変数より強い。--server は settings.json より強く、画面では変えられない手で書いたつなぎ先になる。引数の誤りは起動の誤りにまとめる(0073)
func TestLoadConfigStartArgs(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("AIBOW_LIB", dir)
	t.Setenv("AIBOW_DB", filepath.Join(dir, "env.db"))
	t.Setenv("AIBOW_SETTINGS", filepath.Join(dir, "settings.json"))
	t.Setenv("AIBOW_CONNECTION", filepath.Join(dir, "connection.json"))
	t.Setenv("AIBOW_SERVER_URL", "http://env:1")

	args, argErr := config.ParseStartArgs([]string{"--db", filepath.Join(dir, "arg.db"), "--server=http://arg:2", "--nope"}, startArgs)
	cfg, err := loadConfig(args, argErr)
	if cfg.dbPath != filepath.Join(dir, "arg.db") {
		t.Errorf("dbPath = %s, want 引数の arg.db", cfg.dbPath)
	}
	if cfg.serverURL != "http://arg:2" || cfg.serverSource != serverArgs {
		t.Errorf("つなぎ先 = %s(%s), want 引数の http://arg:2", cfg.serverURL, cfg.serverSource)
	}
	if err == nil || !strings.Contains(err.Error(), "--nope") {
		t.Errorf("引数の誤りが起動の誤りに入っていない: %v", err)
	}
	c := newConnection(cfg)
	if c.editable() == nil {
		t.Error("--server で決めたつなぎ先を画面で変えられる")
	}
}
