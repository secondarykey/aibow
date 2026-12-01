package main

// config.go: 起動時の設定を、起動の引数と環境変数から読む部分(引数が強い。0073)。

import (
	"cmp"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/secondarykey/aibow"
	"github.com/secondarykey/aibow/config"
	"github.com/secondarykey/aibow/engine"
	"github.com/secondarykey/aibow/format"
	"github.com/secondarykey/aibow/log"
	"github.com/secondarykey/aibow/models"
	"github.com/secondarykey/aibow/ui"
)

// 既定では、カレントフォルダの中の lib フォルダ(llama.cpp)と models フォルダ(モデル)を使う。
// _cmd/aibow で起動すると(wails3 dev / wails3 task run も _cmd/aibow で動く)、
// _cmd/aibow/lib と _cmd/aibow/models が使われる。
// lib と models はモデルを動かすこのアプリの持ち物なので、アプリのフォルダに置く。
// 別の場所に置いたとき(worktree から本体の lib を使うときなど)だけ環境変数で指定する。
type appConfig struct {
	engine       engine.Config
	catalog      models.Catalog
	dbPath       string // 会話を保存する SQLite のファイル
	settingsPath string // 設定ファイル(settings.json。手で書く設定。今は MCP のサーバーだけ)
	toolsPath    string // ツールの扱いの PC の既定(tools.json。画面で変えたものを aibow が書く)
	mcpPath      string // 画面から足した MCP のサーバー(mcp.json。aibow が書く。0034)
	windowPath   string // ウィンドウの位置と大きさ(window.json。閉じるときに aibow が書く。windowstate.go)
	placesPath   string // 画面で足したモデルの置き場所(model-places.json。アプリモードのときだけ使う。config/modelplaces.go)
	connPath     string // 画面で決めた aibow-server のつなぎ先とログイン(connection.json。aibow が書く。0019)
	wsPath       string // ワークスペース(workspaces.json。PC のフォルダの組。aibow が書く。0035)
	initialModel string // AIBOW_MODEL。空なら最後に使ったモデル → 一覧の先頭(書式に対応している最初のモデル)

	// settings は settings.json の中身。settingsErr は読めなかった理由(settings.json の MCP のサーバーは使わずに起動し、お知らせで伝える。startMCP)
	settings    config.SettingsFile
	settingsErr error
	// serverURL は生成を頼む aibow-server のつなぎ先(settings.json の serverUrl > 環境変数 AIBOW_SERVER_URL > 画面で決めたもの。loadServer)。
	// 空なら今までどおりアプリの中で llama.cpp を動かす。書けば llama.cpp を読み込まず、aibow-server につなぎに行く(0015 の 1・20)
	serverURL string
	// serverKey・serverCert は、aibow-server の API キーと証明書のファイル(settings.json の serverKey・serverCert > 環境変数 AIBOW_SERVER_KEY・AIBOW_SERVER_CERT。0017 の 10-2)。
	// 画面で決めたつなぎ先なら、serverKey はアプリ用のトークン、serverPin は信頼した証明書のフィンガープリント(0019)
	serverKey, serverCert, serverPin string
	// serverSource はつなぎ先をどこで決めたか(serverSettings・serverEnv・serverScreen。つながないなら空)。
	// 手で書いた値(settings.json・環境変数)が画面の値より強い(0019 の決定事項 5)
	serverSource string
	// conn は connection.json の中身(画面で決めたつなぎ先。手で書いた値があれば使わないが、画面に出すために読む)
	conn config.ConnectionFile

	// app は、画面で変えられるアプリ全体の設定の初期値。
	// DB にまだ値が無いときだけ使う(画面で一度変えると DB の値が優先される)。
	app aibow.AppSettings

	// notices は起動時に画面のトーストで伝えること(使われなくなった環境変数など)。ログにも出す
	notices []string
}

// startArgs は、環境変数の代わりに書ける起動の引数(0073 の決定事項 6)。
// 鍵(AIBOW_SERVER_KEY)はプロセスの一覧から見えるので引数にしない。画面で変えられる4つの設定(会話の上限・返事の上限・GPU の層数・presence penalty)は、
// 環境変数が「DB にまだ値が無いときの初期値」で、引数にすると「書いたのに効かない」が起きるので引数にしない(決定事項 2・3)。
var startArgs = []config.StartArg{
	{Name: "lib", Env: "AIBOW_LIB"},
	{Name: "models-dir", Env: "AIBOW_MODELS_DIR"},
	{Name: "model", Env: "AIBOW_MODEL"},
	{Name: "image-max-tokens", Env: "AIBOW_IMAGE_MAX_TOKENS"},
	{Name: "llama-log", Env: "AIBOW_LLAMA_LOG", Mark: true},
	{Name: "db", Env: "AIBOW_DB"},
	{Name: "settings", Env: "AIBOW_SETTINGS"},
	{Name: "tools", Env: "AIBOW_TOOLS"},
	{Name: "mcp", Env: "AIBOW_MCP"},
	{Name: "window", Env: "AIBOW_WINDOW"},
	{Name: "model-places", Env: "AIBOW_MODEL_PLACES"},
	{Name: "connection", Env: "AIBOW_CONNECTION"},
	{Name: "workspaces", Env: "AIBOW_WORKSPACES"},
	{Name: "log-dir", Env: "AIBOW_LOG_DIR"},
	{Name: "server", Env: "AIBOW_SERVER_URL"},
	{Name: "server-cert", Env: "AIBOW_SERVER_CERT"},
}

// loadConfig は起動の設定を読む。強さの順は 起動の引数 > 環境変数 > 既定(0073)。
// args は main が最初に読んだ起動の引数、argErr はその誤り(ほかの誤りとまとめて画面に出す)。
func loadConfig(args config.StartArgs, argErr error) (appConfig, error) {
	env := config.Env{Args: args}
	if argErr != nil {
		env.Add(argErr)
	}
	c := appConfig{
		engine: engine.Config{
			LibPath:  env.String("AIBOW_LIB", "lib"),
			LlamaLog: env.Lookup("AIBOW_LLAMA_LOG") == "1",
			// 画像1枚のトークン数の上限(0030 の決定事項 22)
			ImageMaxTokens: env.Int("AIBOW_IMAGE_MAX_TOKENS", engine.DefaultImageMaxTokens),
		},
		catalog: models.Catalog{
			ModelsDir: env.String("AIBOW_MODELS_DIR", "models"),
			OllamaDir: models.OllamaDir(),
		},
		dbPath:       env.String("AIBOW_DB", configFile("aibow.db")),
		settingsPath: env.String("AIBOW_SETTINGS", configFile("settings.json")),
		toolsPath:    env.String("AIBOW_TOOLS", configFile("tools.json")),
		mcpPath:      env.String("AIBOW_MCP", configFile("mcp.json")),
		windowPath:   env.String("AIBOW_WINDOW", configFile("window.json")),
		placesPath:   env.String("AIBOW_MODEL_PLACES", configFile("model-places.json")),
		connPath:     env.String("AIBOW_CONNECTION", configFile("connection.json")),
		wsPath:       env.String("AIBOW_WORKSPACES", configFile("workspaces.json")),
		initialModel: env.Lookup("AIBOW_MODEL"),
		// 既定のシステムプロンプトなど、環境変数で変えない初期値は ui にある(aibow-server のブラウザの会話と同じ既定にするため)
		app: ui.InitialAppSettings(ui.InitialValues{
			GPULayers:       env.Int("AIBOW_GPU_LAYERS", 999), // 999 = 全部 GPU に載せる
			PresencePenalty: env.Float("AIBOW_PRESENCE_PENALTY", 1.5),
			HistoryTokens:   env.Int("AIBOW_HISTORY_TOKENS", 8192),
			ReplyTokens:     env.Int("AIBOW_MAX_TOKENS", 8192),
		}),
	}
	// settings.json は MCP のサーバーとつなぎ先を書く場所。読めなくても起動は止めない(MCP は使わない。つなぎ先は環境変数を使う)
	c.settings, c.settingsErr = config.LoadSettingsFile(c.settingsPath)
	c.loadServer(&env)

	// AIBOW_CTX(コンテキスト長)は、会話の上限 + 返事の上限から aibow が計算するようになったので使わない
	if v := os.Getenv("AIBOW_CTX"); v != "" {
		c.notices = append(c.notices, fmt.Sprintf("環境変数 AIBOW_CTX(%s)は使われなくなりました。"+
			"作業領域の大きさは「会話の上限 + 返事の上限」から計算します。"+
			"会話の上限は AIBOW_HISTORY_TOKENS、返事の上限は AIBOW_MAX_TOKENS か、画面の設定で変えてください", v))
	}
	for _, n := range []struct {
		key string
		v   int
	}{{"AIBOW_HISTORY_TOKENS", c.app.Defaults.HistoryTokens}, {"AIBOW_MAX_TOKENS", c.app.Defaults.ReplyTokens}} {
		if n.v <= 0 {
			env.Add(fmt.Errorf("%s は 1 以上で指定してください: %d", n.key, n.v))
		}
	}
	// aibow-server につなぐときは llama.cpp を読み込まないので、lib が無くてもよい。
	// 初めての PC で画面からつなぐときは、ここで起動に失敗してから設定の画面の「サーバー」のタブでつなぐ(タブは起動に失敗しても使える。0019)
	if _, err := os.Stat(c.engine.LibPath); err != nil && c.serverURL == "" {
		env.Add(c.libMissing())
	}
	if c.dbPath == "" {
		env.Add(errors.New("会話を保存する場所が決められません。起動の引数 --db か環境変数 AIBOW_DB で DB ファイルの場所を指定してください"))
	}
	return c, env.Err()
}

// libMissing は、lib が無く、つなぐ先も無いので起動できないときのエラー。相対パスのままだと「どこを探したのか」が分からないので、絶対パスで出す。
// 信頼したつなぎ先(connection.json の known)があるのは、ログインの画面の設定からアプリモードに戻した・「接続」したが起動し直す前に戻したとき。
// 戻すのは自分で選んだことなので、ログインを促さず、llama.cpp が要ることと、aibow-server を使うときの道を出す(0047 の決定事項 17)
func (c appConfig) libMissing() error {
	lib := absPath(c.engine.LibPath)
	if k := c.conn.Trusted(); k.URL != "" {
		return fmt.Errorf("llama.cpp のフォルダが見つかりません: %s(アプリモードで動かすのに要ります)。"+
			"aibow-server を使うときは、設定の画面の「サーバー」で「接続」してください(前に信頼した aibow-server(%s)を覚えています)", lib, k.URL)
	}
	return fmt.Errorf("llama.cpp のフォルダが見つかりません: %s\n"+
		"(相対パスはカレントフォルダが基準です。_cmd/aibow で起動するか、起動の引数 --lib か環境変数 AIBOW_LIB で場所を指定してください。"+
		"取得方法は README.md の「llama.cpp の取得」を参照。"+
		"aibow-server につないで使うなら llama.cpp は要りません。設定の画面の「サーバー」のタブで「接続」し、起動し直してください)", lib)
}

// つなぎ先をどこで決めたか(appConfig.serverSource)。決め方は aibow-cli と同じものを使う(config.ResolveServer。0071)
const (
	serverArgs     = config.ServerFromArgs     // 起動の引数 --server(手で書いた。0073)
	serverSettings = config.ServerFromSettings // settings.json の serverUrl(手で書いた)
	serverEnv      = config.ServerFromEnv      // 環境変数 AIBOW_SERVER_URL(手で書いた)
	serverScreen   = config.ServerFromScreen   // 画面で決めた(connection.json)
)

// loadServer は aibow-server のつなぎ先を決める。強い順に settings.json の serverUrl > 環境変数 AIBOW_SERVER_URL(0015 の 20)> 画面で決めたもの(connection.json)。
// 手で書いた値があれば、画面の値は使わない(書いたのに効かない、が起きないように。0019 の決定事項 5)。どれも無ければアプリモード。
// 順番そのものは config.ResolveServer にある(aibow-cli と同じ順にするため。0071 の決定事項 15)。ここはファイルと環境変数を読んで渡す。
func (c *appConfig) loadServer(env *config.Env) {
	// --server と AIBOW_SERVER_URL は同じ設定だが、強さの順が違う(引数 > settings.json > 環境変数。0073 の決定事項 4)ので、どちらで書いたかで分けて渡す
	url, urlFrom := env.Args.Get("AIBOW_SERVER_URL")
	if err := config.CheckServerURL(url); err != nil {
		env.Add(fmt.Errorf("%s: %w", urlFrom, err))
		url = ""
	}
	var argURL, envURL string
	if urlFrom == "AIBOW_SERVER_URL" {
		envURL = url
	} else {
		argURL = url
	}
	cert, certFrom := env.Args.Get("AIBOW_SERVER_CERT")
	var argCert, envCert string
	if certFrom == "AIBOW_SERVER_CERT" {
		envCert = cert
	} else {
		argCert = cert
	}
	// 画面に出すため、手で書いてあっても読んでおく(読めなければお知らせで伝え、無いものとして起動する)
	conn, err := config.LoadConnectionFile(c.connPath)
	if err != nil {
		c.notices = append(c.notices, err.Error())
	}
	c.conn = conn
	t := config.ResolveServer(config.ServerSources{
		ArgURL: argURL, ArgCert: argCert, Settings: c.settings, EnvURL: envURL,
		EnvKey: os.Getenv("AIBOW_SERVER_KEY"), EnvCert: envCert, Conn: conn,
	})
	c.serverURL, c.serverSource = t.URL, t.Source
	c.serverKey, c.serverCert, c.serverPin = t.Key, t.Cert, t.Pin
	if t.TokenErr != nil {
		c.notices = append(c.notices, t.TokenErr.Error()+"。設定の画面の「サーバー」で、もう一度ログインしてください")
	}
	if t.TokenUnprotected {
		log.Warnf("aibow-server のログイン(アプリ用のトークン)を、暗号化せずに保存しています(この OS では暗号化できません): %s", absPath(c.connPath))
	}
}

// configFile は、DB ファイル・設定ファイルの既定の場所。Windows では %APPDATA%\aibow\<name>。
// lib / models と違ってアプリのフォルダに置かないのは、会話と設定は利用者のデータで、
// アプリを入れ直したり、別のフォルダから起動したりしても残ってほしいから。
func configFile(name string) string {
	dir, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "aibow", name)
}

// absPath はログに出すためにパスを絶対パスにする。空や変換できないときはそのまま返す
// (空のまま Abs に渡すとカレントフォルダになり、設定されているように見えてしまう)。
func absPath(p string) string {
	if p == "" {
		return p
	}
	if a, err := filepath.Abs(p); err == nil {
		return a
	}
	return p
}

// pickInitialModel は起動時に読み込むモデルを決める。
// AIBOW_MODEL → 最後に使ったモデル → 一覧の先頭(書式に対応している最初のモデル)、の順。
// 指定したモデルと最後に使ったモデルは、書式に未対応でもそのまま読み込む(画面のお知らせで未対応と伝わる。選んだのは利用者なので)。
func pickInitialModel(cfg appConfig, app aibow.AppSettings, list []models.Entry) (models.Entry, error) {
	if cfg.initialModel != "" {
		return cfg.catalog.Find(cfg.initialModel)
	}
	if app.Workspace.Model != "" {
		m, err := cfg.catalog.Find(app.Workspace.Model)
		if err == nil {
			return m, nil
		}
		// 消したモデルなどで見つからなくても、一覧の先頭で起動する
		log.Warnf("最後に使ったモデルが見つかりません(%v)。一覧の先頭を使います", err)
	}
	if len(list) == 0 {
		return models.Entry{}, fmt.Errorf("モデルが1つも見つかりません。models フォルダに GGUF を置くか、ollama pull してください")
	}
	// models フォルダに未対応のモデル(gemma4 など)を置いただけで、それを読み込んで始まらないように、種類を GGUF の先頭だけ読んで確かめる
	for _, m := range list {
		h, err := models.ReadHeader(m.Path)
		if err == nil && format.ForModel(h.Arch, h.ChatTemplate) != nil {
			return m, nil
		}
		log.Infof("モデル %s の書式(種類: %s)には未対応なので、起動のときのモデルにしません", m.Name, cmp.Or(h.Arch, "読めない"))
	}
	return list[0], nil // 対応しているモデルが無ければ先頭(画面のお知らせで未対応と伝わる)
}
