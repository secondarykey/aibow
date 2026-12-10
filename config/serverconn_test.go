package config

import "testing"

// つなぎ先の強さの順:起動の引数(0073)> settings.json > 環境変数 > connection.json。手で書いたときは、手で書いた鍵と証明書を使う(0071 の決定事項 15)。
func TestResolveServer(t *testing.T) {
	conn := ConnectionFile{ServerURL: "https://screen:8089", Fingerprint: "AA:BB"}
	if err := conn.SetToken("tok"); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name string
		in   ServerSources
		want ServerTarget
	}{
		{"何も無い", ServerSources{}, ServerTarget{}},
		{"画面", ServerSources{Conn: conn},
			ServerTarget{URL: "https://screen:8089", Source: ServerFromScreen, Key: "tok", Pin: "AA:BB"}},
		{"環境変数が画面より強い", ServerSources{EnvURL: "http://env:1", EnvKey: "ek", EnvCert: "ec", Conn: conn},
			ServerTarget{URL: "http://env:1", Source: ServerFromEnv, Key: "ek", Cert: "ec"}},
		{"起動の引数がいちばん強い。証明書も引数が強く、鍵は手で書いたもの", ServerSources{
			ArgURL: "http://arg:1", ArgCert: "ac", Settings: SettingsFile{ServerURL: "http://set:1", ServerKey: "sk", ServerCert: "sc"}, EnvURL: "http://env:1", Conn: conn},
			ServerTarget{URL: "http://arg:1", Source: ServerFromArgs, Key: "sk", Cert: "ac"}},
		{"引数が無ければ settings.json が強い", ServerSources{
			Settings: SettingsFile{ServerURL: "http://set:1", ServerKey: "sk"}, EnvURL: "http://env:1", EnvKey: "ek", EnvCert: "ec", Conn: conn},
			ServerTarget{URL: "http://set:1", Source: ServerFromSettings, Key: "sk", Cert: "ec"}},
	}
	for _, tt := range tests {
		got := ResolveServer(tt.in)
		got.TokenUnprotected = false // OS で暗号化できるかによる
		if got != tt.want {
			t.Errorf("%s: %+v, want %+v", tt.name, got, tt.want)
		}
	}
}

func TestSameServerURL(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{
		{"http://h:1", "http://h:1/", true},
		{"http://h:1/v1", " http://h:1", true},
		{"http://h:1", "http://h:2", false},
		{"", "", false},
	} {
		if got := SameServerURL(c.a, c.b); got != c.want {
			t.Errorf("SameServerURL(%q, %q) = %v", c.a, c.b, got)
		}
	}
}
