package config

// serverconn.go: aibow-server のつなぎ先・鍵・証明書を、どの設定から取るかを決める(0071 の決定事項 15)。
//
// 画面のアプリ(_cmd/aibow)と aibow-cli の両方が使う。順番を1か所で決め、2か所でずれないようにするため
// (前は画面のアプリの main の loadServer にあった)。ここはファイルも環境変数も読まない。
// 読んだ中身を受け取って選ぶだけにして、テストで組み合わせを並べやすくしている。

import (
	"cmp"
	"strings"
)

// つなぎ先をどこで決めたか(ServerTarget.Source)。
const (
	ServerFromArgs     = "args"     // 画面のアプリの起動の引数 --server(手で書いた。0073)
	ServerFromSettings = "settings" // settings.json の serverUrl(手で書いた)
	ServerFromEnv      = "env"      // 環境変数 AIBOW_SERVER_URL(手で書いた)
	ServerFromScreen   = "screen"   // 画面で決めた(connection.json)
)

// ServerSources は、つなぎ先を決めるのに使う設定の中身。呼ぶ側が読んで渡す。
type ServerSources struct {
	ArgURL   string         // 画面のアプリの起動の引数 --server(形を確かめたもの。0073)
	ArgCert  string         // 画面のアプリの起動の引数 --server-cert
	Settings SettingsFile   // settings.json(serverUrl・serverKey・serverCert)
	EnvURL   string         // AIBOW_SERVER_URL(形を確かめたもの。誤りなら空にして渡す)
	EnvKey   string         // AIBOW_SERVER_KEY
	EnvCert  string         // AIBOW_SERVER_CERT
	Conn     ConnectionFile // connection.json(画面で決めたつなぎ先とアプリ用のトークン)
}

// ServerTarget は、決めたつなぎ先と、そこへの鍵と証明書。URL が空なら、どこにもつながない(アプリモード)。
type ServerTarget struct {
	URL    string
	Source string // ServerFromSettings など(URL が空なら空)
	// Key は API キーかアプリ用のトークン。Cert は信頼する証明書のファイル(手で書いたとき)。
	// Pin は信頼した証明書のフィンガープリント(画面でつないだとき)
	Key, Cert, Pin string
	// TokenErr は、connection.json のトークンを戻せなかった理由(画面でログインし直せば直る)。そのときも URL は使う
	TokenErr error
	// TokenUnprotected は、connection.json のトークンを暗号化せずに保存しているか(この OS では暗号化できない)。呼ぶ側が注意を出す
	TokenUnprotected bool
}

// ResolveServer は、つなぎ先を決める。強い順に 起動の引数 --server(0073)> settings.json の serverUrl > 環境変数 AIBOW_SERVER_URL(0015 の 20)> 画面で決めたもの(connection.json)。
// 手で書いた値があれば、画面の値は使わない(書いたのに効かない、が起きないように。0019 の決定事項 5)。
// 手で書いたときの鍵は settings.json の serverKey > 環境変数 AIBOW_SERVER_KEY(鍵は引数にしない。0073 の決定事項 2)、
// 証明書は --server-cert > settings.json の serverCert > 環境変数 AIBOW_SERVER_CERT。
func ResolveServer(s ServerSources) ServerTarget {
	switch {
	case s.ArgURL != "":
		return s.handWritten(s.ArgURL, ServerFromArgs)
	case s.Settings.ServerURL != "":
		return s.handWritten(s.Settings.ServerURL, ServerFromSettings)
	case s.EnvURL != "":
		return s.handWritten(s.EnvURL, ServerFromEnv)
	case s.Conn.ServerURL != "":
		t := ServerTarget{URL: s.Conn.ServerURL, Source: ServerFromScreen, Pin: s.Conn.Fingerprint}
		t.Key, t.TokenErr = s.Conn.PlainToken()
		t.TokenUnprotected = s.Conn.Token != "" && !s.Conn.TokenProtected()
		return t
	}
	return ServerTarget{}
}

func (s ServerSources) handWritten(url, source string) ServerTarget {
	return ServerTarget{
		URL: url, Source: source,
		Key:  cmp.Or(s.Settings.ServerKey, s.EnvKey),
		Cert: cmp.Or(s.ArgCert, s.Settings.ServerCert, s.EnvCert),
	}
}

// SameServerURL は、a と b が同じ aibow-server を指すか(前後の空白・末尾の /・/v1 を除いて比べる。api/client の New と同じ形にそろえる)。
// a が空なら false。
func SameServerURL(a, b string) bool {
	return a != "" && normalServerURL(a) == normalServerURL(b)
}

func normalServerURL(u string) string {
	u = strings.TrimRight(strings.TrimSpace(u), "/")
	return strings.TrimSuffix(u, "/v1")
}
