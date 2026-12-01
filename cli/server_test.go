package cli

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/secondarykey/aibow/config"
)

// つなぎ先と鍵と証明書の強さの順(0071 の決定事項 4・5・15。完了の条件 6)
func TestResolveServer(t *testing.T) {
	dir := t.TempDir()
	settingsPath := filepath.Join(dir, "settings.json")
	connPath := filepath.Join(dir, "connection.json")
	keyPath := filepath.Join(dir, "key.txt")
	if err := os.WriteFile(keyPath, []byte("file-key\nほかの行\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	conn := config.ConnectionFile{ServerURL: "https://screen:8089", Fingerprint: "AA",
		Known: &config.KnownServer{URL: "https://known:8089", Fingerprint: "KK"}}
	if err := conn.SetToken("app-token"); err != nil {
		t.Fatal(err)
	}
	if err := conn.Save(connPath); err != nil {
		t.Fatal(err)
	}
	writeSettings := func(body string) {
		if err := os.WriteFile(settingsPath, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	tests := []struct {
		name     string
		settings string
		env      map[string]string
		argv     []string
		want     target
	}{
		{"何も書かなければ画面で決めたつなぎ先とアプリ用のトークン", `{}`, nil, nil,
			target{url: "https://screen:8089", key: "app-token", pin: "AA"}},
		{"AIBOW_API_KEY がアプリの鍵より強い", `{}`, map[string]string{"AIBOW_API_KEY": "env-key"}, nil,
			target{url: "https://screen:8089", key: "env-key", pin: "AA"}},
		{"--key-file", `{}`, nil, []string{"--key-file", keyPath},
			target{url: "https://screen:8089", key: "file-key", pin: "AA"}},
		{"--server が違う先ならアプリの鍵は渡さない", `{}`, nil, []string{"--server", "http://other:8089"},
			target{url: "http://other:8089"}},
		{"--server が信頼したつなぎ先ならそのフィンガープリント", `{}`, nil, []string{"--server", "https://known:8089/"},
			target{url: "https://known:8089/", pin: "KK"}},
		{"--fingerprint がいちばん強い", `{}`, nil, []string{"--server", "https://known:8089", "--fingerprint", "FF"},
			target{url: "https://known:8089", pin: "FF"}},
		{"環境変数のつなぎ先が画面より強い", `{}`, map[string]string{"AIBOW_SERVER_URL": "http://env:1", "AIBOW_SERVER_KEY": "ek"}, nil,
			target{url: "http://env:1", key: "ek"}},
		{"settings.json が環境変数より強い(アプリと同じ順)", `{"serverUrl": "http://set:1", "serverKey": "sk"}`,
			map[string]string{"AIBOW_SERVER_URL": "http://env:1"}, nil,
			target{url: "http://set:1", key: "sk"}},
	}
	for _, tt := range tests {
		writeSettings(tt.settings)
		env := Env{SettingsPath: settingsPath, ConnPath: connPath, Getenv: func(k string) string { return tt.env[k] }}
		a, err := Parse(append([]string{"-p", "x"}, tt.argv...))
		if err != nil {
			t.Fatal(err)
		}
		got, err := resolveServer(a, env)
		if err != nil {
			t.Errorf("%s: %v", tt.name, err)
			continue
		}
		got.from, got.keyFrom = "", ""
		if got != tt.want {
			t.Errorf("%s: %+v, want %+v", tt.name, got, tt.want)
		}
	}

	// どこにも無ければ aibow-server の既定
	env := Env{SettingsPath: filepath.Join(dir, "none.json"), ConnPath: filepath.Join(dir, "none2.json"), Getenv: func(string) string { return "" }}
	if got, _ := resolveServer(Args{}, env); got.url != DefaultServer || got.key != "" {
		t.Errorf("既定: %+v", got)
	}
	// --server の形が違う・鍵のファイルが無いのは引数の誤り
	for _, argv := range [][]string{{"--server", "ftp://x"}, {"--key-file", filepath.Join(dir, "none.txt")}} {
		a, _ := Parse(append([]string{"-p", "x"}, argv...))
		if _, err := resolveServer(a, env); !IsUsage(err) {
			t.Errorf("%v: %v", argv, err)
		}
	}
}
