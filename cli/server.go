package cli

// server.go: つなぎ先・鍵・証明書を決める(決定事項 4・5・15)。
//
// aibow-cli は aibow-server につなぐクライアントなので、つなぎ先は server.json ではなく「その PC でどう起動するか」の設定で決める。
// 引数が無ければ、画面のアプリと同じつなぎ先(config.ResolveServer。settings.json > AIBOW_SERVER_URL > connection.json)。
// 同じ PC の同じ人なら、何も書かずにアプリのサーバーモードと同じ先につながる。

import (
	"bufio"
	"cmp"
	"fmt"
	"io"
	"os"
	"strings"

	apiclient "github.com/secondarykey/aibow/api/client"
	"github.com/secondarykey/aibow/config"
	"github.com/secondarykey/aibow/log"
)

// DefaultServer は、どこにもつなぎ先が無いときのつなぎ先(aibow-server の既定)。
const DefaultServer = "http://127.0.0.1:8089"

// target は、決めたつなぎ先と鍵と証明書。
type target struct {
	url  string
	from string // どこで決めたか(ログに出す)
	key  string
	// keyFrom は鍵をどこから取ったか(ログに出す。鍵そのものは出さない)。無ければ空
	keyFrom string
	cert    string // 信頼する証明書のファイル(settings.json の serverCert など)
	pin     string // 信頼する証明書のフィンガープリント
}

// resolveServer はつなぎ先・鍵・証明書を決める。
//
// つなぎ先:--server > 画面のアプリと同じ決め方(settings.json の serverUrl > AIBOW_SERVER_URL > connection.json)> http://127.0.0.1:8089。
// 鍵:AIBOW_API_KEY > --key-file > つなぎ先がアプリと同じときだけアプリの鍵(settings.json の serverKey・AIBOW_SERVER_KEY・connection.json のアプリ用のトークン)。
// 鍵を引数に置かないのは、プロセスの一覧からほかの人に見えるため。
// 証明書:--fingerprint > つなぎ先がアプリと同じときのアプリの証明書 > connection.json の信頼したつなぎ先(known)が同じときのフィンガープリント。
// どれも無く、OS が信頼していない証明書なら、つなぐときにエラーになる(非対話なので、初めての証明書を人に確かめられない)。
func resolveServer(a Args, env Env) (target, error) {
	envURL := env.getenv("AIBOW_SERVER_URL")
	if err := config.CheckServerURL(envURL); err != nil {
		return target{}, usagef("AIBOW_SERVER_URL: %v", err)
	}
	if err := config.CheckServerURL(a.Server); err != nil {
		return target{}, usagef("--server: %v", err)
	}
	settings, err := config.LoadSettingsFile(env.SettingsPath)
	if err != nil {
		log.Warnf("%v(settings.json のつなぎ先は使いません)", err)
	}
	conn, err := config.LoadConnectionFile(env.ConnPath)
	if err != nil {
		log.Warnf("%v(画面で決めたつなぎ先は使いません)", err)
	}
	app := config.ResolveServer(config.ServerSources{
		Settings: settings, EnvURL: envURL,
		EnvKey: env.getenv("AIBOW_SERVER_KEY"), EnvCert: env.getenv("AIBOW_SERVER_CERT"), Conn: conn,
	})

	t := target{url: DefaultServer, from: "既定"}
	switch {
	case a.Server != "":
		t.url, t.from = a.Server, "--server"
	case app.URL != "":
		t.url, t.from = app.URL, sourceName(app.Source)
	}
	sameAsApp := config.SameServerURL(app.URL, t.url)

	key, err := readKeyFile(a.KeyFile)
	if err != nil {
		return target{}, err
	}
	switch {
	case env.getenv("AIBOW_API_KEY") != "":
		t.key, t.keyFrom = env.getenv("AIBOW_API_KEY"), "AIBOW_API_KEY"
	case key != "":
		t.key, t.keyFrom = key, "--key-file"
	case sameAsApp && app.Key != "":
		t.key, t.keyFrom = app.Key, sourceName(app.Source)
	case sameAsApp && app.TokenErr != nil:
		log.Warnf("画面で決めたつなぎ先のログインを読めません(鍵なしでつなぎます): %v", app.TokenErr)
	}

	switch {
	case a.Fingerprint != "":
		t.pin = a.Fingerprint
	case sameAsApp && (app.Pin != "" || app.Cert != ""):
		t.pin, t.cert = app.Pin, app.Cert
	default:
		if k := conn.Trusted(); config.SameServerURL(k.URL, t.url) {
			t.pin = k.Fingerprint
		}
	}
	return t, nil
}

// readKeyFile は --key-file の1行目(API キー)を読む。path が空なら空。
func readKeyFile(path string) (string, error) {
	if path == "" {
		return "", nil
	}
	f, err := os.Open(path)
	if err != nil {
		return "", usagef("--key-file のファイルを読めません: %v", err)
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Scan()
	key := strings.TrimSpace(sc.Text())
	if key == "" {
		return "", usagef("--key-file のファイル %s の1行目に API キーがありません", path)
	}
	return key, nil
}

func sourceName(source string) string {
	switch source {
	case config.ServerFromSettings:
		return "settings.json"
	case config.ServerFromEnv:
		return "AIBOW_SERVER_URL"
	case config.ServerFromScreen:
		return "画面で決めたつなぎ先(connection.json)"
	}
	return source
}

// newClient は、決めたつなぎ先の api/client を作る(まだつながない)。
func newClient(t target) (*apiclient.Client, error) {
	c := apiclient.New(t.url)
	c.SetKey(t.key)
	c.OnServerVersion(func(server, minApp string) {
		// 古い aibow-server でも止めず、ログに残すだけ(画面のアプリと同じ。決定事項 18)
		log.Infof("aibow-server(%s)のバージョンは %s です(対応するアプリは %s から)", c.URL(), server, cmp.Or(minApp, "不明"))
	})
	if t.cert != "" {
		if err := c.TrustCert(t.cert); err != nil {
			return nil, err
		}
	}
	if t.pin != "" {
		c.PinCert(t.pin)
	}
	log.Infof("aibow-server につなぎます: %s(つなぎ先を決めた場所: %s。鍵: %s)", c.URL(), t.from, cmp.Or(t.keyFrom, "なし"))
	return c, nil
}

// Env は、aibow-cli が外から受け取るもの(標準入出力・環境変数・設定ファイルの場所)。テストで差し替える。
type Env struct {
	Stdin          io.Reader
	Stdout, Stderr io.Writer
	// StdinTerminal は、標準入力が端末のままか(パイプやファイルでつないでいない。main が os.Stdin から決める)。
	// そのとき依頼の文が無ければ、待たずに終える(prompt.go)
	StdinTerminal bool
	// StderrTerminal は、標準エラーが端末か(人が見ている)。そのときだけ、返事を待っている間の様子を出す(progress.go)
	StderrTerminal bool
	// Getenv は環境変数を読む(nil なら os.Getenv)
	Getenv func(string) string
	// SettingsPath・ConnPath は、画面のアプリの settings.json・connection.json(つなぎ先を決めるのに読むだけ。書かない)
	SettingsPath, ConnPath string
	// Cwd は今いるフォルダ(--add-dir が無いときに読むだけのフォルダにする。--continue の最後の会話もフォルダごと)
	Cwd string
	// SessionsPath は、--continue で続ける最後の会話を覚えるファイル(cli-sessions.json。空なら覚えない。sessions.go)
	SessionsPath string
	// Version は aibow-cli のバージョン(MCP のサーバーに名乗る)
	Version string
}

func (e Env) getenv(key string) string {
	if e.Getenv == nil {
		return os.Getenv(key)
	}
	return e.Getenv(key)
}

// errorf は、標準エラーに理由を1行書く(終了コード 1・2 のとき。決定事項 11)。
func (e Env) errorf(format string, args ...any) {
	fmt.Fprintf(e.Stderr, "aibow-cli: "+format+"\n", args...)
}
