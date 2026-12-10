package config

import (
	"strings"
	"testing"
)

var testStartArgs = []StartArg{
	{Name: "db", Env: "AIBOW_DB"},
	{Name: "log-dir", Env: "AIBOW_LOG_DIR"},
	{Name: "image-max-tokens", Env: "AIBOW_IMAGE_MAX_TOKENS"},
	{Name: "llama-log", Env: "AIBOW_LLAMA_LOG", Mark: true},
}

// 書き方(--名前 値・--名前=値・-名前 値・印)と、誤りがあっても読めた分は使うこと(0073 の決定事項 5・6)。
func TestParseStartArgs(t *testing.T) {
	got, err := ParseStartArgs([]string{"--db", "D:/x.db", "-log-dir=D:/logs", "--llama-log", "--nope", "--image-max-tokens"}, testStartArgs)
	if got.Lookup("AIBOW_DB") != "D:/x.db" || got.Lookup("AIBOW_LOG_DIR") != "D:/logs" || got.Lookup("AIBOW_LLAMA_LOG") != "1" {
		t.Errorf("読めた分 = %+v", got)
	}
	if err == nil || !strings.Contains(err.Error(), "--nope") || !strings.Contains(err.Error(), "--image-max-tokens に値がありません") {
		t.Errorf("誤り = %v", err)
	}
	if _, err := ParseStartArgs([]string{"D:/file.txt"}, testStartArgs); err == nil {
		t.Error("名前の無い引数を誤りにしていない")
	}
}

// 引数 > 環境変数 > 既定。誤りの文には、書いた引数の名前を出す(0073 の決定事項 4)。
func TestEnvArgsFirst(t *testing.T) {
	t.Setenv("AIBOW_DB", "env.db")
	t.Setenv("AIBOW_LOG_DIR", "envlogs")
	args, _ := ParseStartArgs([]string{"--db", "arg.db", "--image-max-tokens", "abc"}, testStartArgs)
	env := Env{Args: args}
	if got := env.String("AIBOW_DB", "def"); got != "arg.db" {
		t.Errorf("AIBOW_DB = %q, want 引数の arg.db", got)
	}
	if got := env.String("AIBOW_LOG_DIR", "def"); got != "envlogs" {
		t.Errorf("AIBOW_LOG_DIR = %q, want 環境変数の envlogs", got)
	}
	if got := env.Int("AIBOW_IMAGE_MAX_TOKENS", 7); got != 7 || env.Err() == nil || !strings.Contains(env.Err().Error(), "--image-max-tokens") {
		t.Errorf("Int = %d, err = %v", got, env.Err())
	}
}
