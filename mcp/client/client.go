// Package client は、aibow を MCP(Model Context Protocol)のクライアントにする部分(mcp/client)。
//
// MCP は、ツールやデータを AI アプリにつなぐための決まりごと。中身は JSON-RPC 2.0 のメッセージのやり取りで、
// ローカルでは「クライアント(aibow)がサーバーを子プロセスとして起動し、標準入出力で1行ずつ JSON を送り合う」(stdio のトランスポート)。
// どこかで動いているサーバーには、同じ JSON を HTTP の POST で送る(Streamable HTTP のトランスポート)。
// やり取りは公式の Go SDK(github.com/modelcontextprotocol/go-sdk)に任せ、送受信したメッセージはログに出して見えるようにする。
//
//	aibow ── 起動する(npx …)──→ MCP のサーバー(別のプロセス)
//	aibow ── tools/list ──────→ ツールの定義(名前・説明・inputSchema)が返る → tool.Tool にしてモデルに見せる
//	aibow ── tools/call ──────→ 結果(content)が返る → ツールの結果としてモデルに渡す
//
// ツールの定義の形は、0004 の tool.Def(名前・説明・引数の JSON Schema)とほぼ同じ。
// なので、遠くのツールも tool.Tool として見せれば、エージェントループ(ルートの agent.go)は何も変えずに使える。
//
// このパッケージは tool を import し、ルートの aibow(LLM・会話の仕組み)は import しない。
// SDK のパッケージ名が mcp なので、こちらは mcp/ の下に置いて client にしている(ステップ5で作るサーバーは mcp/server に並べる)。
package client

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/secondarykey/aibow/internal/proc"
	"github.com/secondarykey/aibow/log"
	"github.com/secondarykey/aibow/tool"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// ServerConfig は MCP のサーバー1つのつなぎ方(settings.json の mcpServers の1つ)。
// 形は、多くのツールで使われている mcpServers に合わせている(ほかのツールの設定をそのまま貼れるように)。
//
// つなぎ方(トランスポート)は2つ。どちらか一方を書く:
//
//	stdio           … command(と args・env)。aibow がサーバーを子プロセスとして起動し、標準入出力で話す
//	Streamable HTTP … url(と headers)。どこかで動いているサーバーに、HTTP で話しかける(イントラの中のサーバーなど)
type ServerConfig struct {
	Command string            `json:"command,omitempty"`
	Args    []string          `json:"args,omitempty"`
	Env     map[string]string `json:"env,omitempty"`

	URL string `json:"url,omitempty"`
	// Headers は、url のサーバーへのリクエストに毎回付ける HTTP ヘッダー(API キーなど)。
	// OAuth(ブラウザでのログイン)には、まだ対応していない(TODO.md の「MCP の OAuth」)
	Headers map[string]string `json:"headers,omitempty"`

	// Type はトランスポートの種類。書かなくてよい(command か url で決まる)。
	// ほかのツールの設定には "type": "stdio" / "http" と書いたものがあるので、読んで確かめる
	Type string `json:"type,omitempty"`

	// StartupTimeout は、起動してつながる(ツールの一覧を受け取る)までの上限の秒数。書かなければ 60 秒。
	// 初回の npx・uv は、パッケージのダウンロードや環境の組み立てで 60 秒を超えることがあるので、サーバーごとに延ばせるようにしている
	StartupTimeout int `json:"startupTimeout,omitempty"`

	// CallTimeout は、ツール1回の実行の上限の秒数。書かなければ 60 秒。
	// サーバーの中で何をするかはサーバーごとに違う(自作の aibow-mcp の run_command は 120 秒まで動く)ので、サーバーごとに変えられるようにしている
	CallTimeout int `json:"callTimeout,omitempty"`
}

// workDirVar は、args と env の値の中で会話の作業フォルダに置き換える文字列。
//
// 作業フォルダはサーバーの起動の引数で渡す。MCP の Roots(クライアントがフォルダを伝える仕組み)は
// 2026-07-28 版で非推奨になり、「設定かツールの引数で渡す」のが新しいやり方のため。
// そのため、これを使うサーバーは作業フォルダごとに1つ起動する。
const workDirVar = "${workdir}"

// Validate は設定の形を確かめる。
func (c ServerConfig) Validate() error {
	if c.StartupTimeout < 0 {
		return fmt.Errorf("startupTimeout は秒数(1 以上)で書いてください: %d", c.StartupTimeout)
	}
	if c.CallTimeout < 0 {
		return fmt.Errorf("callTimeout は秒数(1 以上)で書いてください: %d", c.CallTimeout)
	}
	switch {
	case c.Type == "sse":
		return errors.New("古い HTTP+SSE のトランスポート(type: sse)には対応していません(MCP の 2025-03-26 版から非推奨)。" +
			"Streamable HTTP(type: http)のサーバーなら、url だけを書けばつなげます")
	case c.Type != "" && c.Type != "stdio" && c.Type != "http" && c.Type != "streamable-http":
		return fmt.Errorf("type %q は知らない種類です(stdio か http。書かなくても command か url で決まります)", c.Type)
	case c.URL != "" && strings.TrimSpace(c.Command) != "":
		return errors.New("command と url の両方があります。どちらか1つにしてください(command はサーバーを起動する、url は動いているサーバーにつなぐ)")
	case c.URL != "":
		if c.Type == "stdio" {
			return errors.New("type が stdio なのに url があります。stdio なら command を書いてください")
		}
		u, err := url.Parse(c.URL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return fmt.Errorf("url %q は http:// か https:// で始まる URL で書いてください", c.URL)
		}
		if strings.Contains(c.URL, workDirVar) || slices.ContainsFunc(slices.Collect(maps.Values(c.Headers)), func(v string) bool { return strings.Contains(v, workDirVar) }) {
			return errors.New("url のサーバーには作業フォルダ(${workdir})を渡せません(別の PC で動いているかもしれず、こちらのフォルダは見えないため)")
		}
		return nil
	case strings.TrimSpace(c.Command) == "":
		return errors.New("command(起動するプログラム)か url(つなぐ先)がありません")
	case c.Type == "http" || c.Type == "streamable-http":
		return errors.New("type が http なのに url がありません")
	}
	return nil
}

// startupTimeout は起動の上限。
func (c ServerConfig) startupTimeout() time.Duration {
	if c.StartupTimeout > 0 {
		return time.Duration(c.StartupTimeout) * time.Second
	}
	return defaultStartupTimeout
}

// callTimeout はツール1回の実行の上限。
func (c ServerConfig) callTimeout() time.Duration {
	if c.CallTimeout > 0 {
		return time.Duration(c.CallTimeout) * time.Second
	}
	return defaultCallTimeout
}

// Equal は、つなぎ方が同じか(設定を差し替えたときに、動いているサーバーを止めるかを決める。Manager.Update)。
// 起動の上限(startupTimeout)も比べる。つながってから変えても効かないが、変えたのに止めないと「保存したのに効かない」に見えるため。
func (c ServerConfig) Equal(o ServerConfig) bool {
	return c.Command == o.Command && slices.Equal(c.Args, o.Args) && maps.Equal(c.Env, o.Env) &&
		c.URL == o.URL && maps.Equal(c.Headers, o.Headers) && c.Type == o.Type &&
		c.StartupTimeout == o.StartupTimeout && c.CallTimeout == o.CallTimeout
}

// isHTTP は url のサーバー(Streamable HTTP)か。
func (c ServerConfig) isHTTP() bool { return c.URL != "" }

// UsesWorkDir は、作業フォルダごとに起動するサーバーか(args か env に ${workdir} があるか)。
// url のサーバーには作業フォルダを渡せないので、いつも false。
func (c ServerConfig) UsesWorkDir() bool {
	if c.isHTTP() {
		return false
	}
	for _, a := range c.Args {
		if strings.Contains(a, workDirVar) {
			return true
		}
	}
	for _, v := range c.Env {
		if strings.Contains(v, workDirVar) {
			return true
		}
	}
	return false
}

// command は、サーバーを起動する exec.Cmd を作る。${workdir} を作業フォルダに置き換え、カレントフォルダも作業フォルダにする。
func (c ServerConfig) command(workDir string) *exec.Cmd {
	expand := func(s string) string { return strings.ReplaceAll(s, workDirVar, workDir) }
	args := make([]string, len(c.Args))
	for i, a := range c.Args {
		args[i] = expand(a)
	}
	cmd := exec.Command(c.Command, args...)
	cmd.Env = os.Environ()
	for k, v := range c.Env {
		cmd.Env = append(cmd.Env, k+"="+expand(v))
	}
	if c.UsesWorkDir() {
		cmd.Dir = workDir
	}
	return cmd
}

// describe はログに出すための、つなぎ方の説明(起動のコマンドか、つなぐ先の url)。
// ヘッダー(API キーなど)はログに出さない。
func (c ServerConfig) describe(workDir string) string {
	if c.isHTTP() {
		return "つなぎます: " + c.URL
	}
	cmd := c.command(workDir)
	return "起動します: " + strings.Join(append([]string{c.Command}, cmd.Args[1:]...), " ")
}

const (
	// defaultStartupTimeout はサーバーの起動(つないでツールの一覧を受け取るまで)の時間の上限の既定。
	// 初回の npx はパッケージをダウンロードするので長めにしている。サーバーごとに startupTimeout で変えられる
	defaultStartupTimeout = 60 * time.Second
	// defaultCallTimeout はツール1回の実行の時間の上限の既定(組み込みのツールの 10 秒より長め。サーバーの中で何をするか分からないため)。
	// サーバーごとに callTimeout で変えられる
	defaultCallTimeout = 60 * time.Second
	// closeWait は、閉じるときに標準入力を閉じてから、サーバーが自分で終わるのを待つ時間。過ぎたら止める
	closeWait = 2 * time.Second
)

// Options は Manager の設定。
type Options struct {
	// Version は、サーバーに名乗る aibow のバージョン(clientInfo)
	Version string
	// Fetch は、aibow の中のサーバー(Local)が出す fetch_url の設定(0036)。nil なら出さない。Manager は使わない
	Fetch *tool.FetchOptions
}

// Manager は settings.json(と画面から足した mcp.json)に書いた MCP のサーバーを起動し、そのツールを渡す。
//
// サーバーは、要る最初の送信のときに起動し(アプリの起動を遅くしないため)、アプリを閉じるまで残す。
// 落ちていたら、次の Start で起動し直す。
// 設定は、動いている間に差し替えられる(Update。0034)。変わったサーバーだけを止め、次に使う送信で新しい設定で起動する。
type Manager struct {
	opt Options

	// configs と names は Update で差し替わるので、mu を持って読む(差し替えるときは新しい map とスライスを作る。読んだ側が持ち続けても壊れない)
	configs map[string]ServerConfig
	names   []string // 名前の順(ツールを並べる順を毎回同じにする。プロンプトが変わると KV キャッシュが効かなくなるため)

	// transport はサーバーへのつなぎ方。本物は子プロセスを起動するか HTTP で話す(realTransport)。テストではプロセスを起動しないものに差し替える。
	// stderr は、子プロセスのサーバーのエラー出力の書き先
	transport func(name string, cfg ServerConfig, workDir string, stderr io.Writer) (mcp.Transport, error)

	mu      sync.Mutex
	running map[serverKey]*server
	closed  bool

	// dropping は、つながりが切れて一覧から外したサーバーを止めている途中のもの(drop)。
	// Close はこれも待つ。待たないと、アプリを閉じたあとに子プロセスが残ったり、
	// 止める途中のログ(SDK の「read error: EOF」など)が Close の後から出たりする
	dropping sync.WaitGroup
}

// serverKey は起動したサーバーの見分け方。${workdir} を使わないサーバーは workDir が空(全部の会話で1つを共有する)。
type serverKey struct {
	name    string
	workDir string
}

// server は起動したサーバー1つ。
type server struct {
	key     serverKey
	session *mcp.ClientSession
	tools   []tool.Tool
	// instructions は、つないだときにサーバーが渡した使い方の説明(MCP の instructions。maxInstructions で切ったもの。0066)。
	// 止めるまで同じものを使う(MCP には説明が変わった知らせが無い。つなぎ直したら受け取り直す)
	instructions string
	// stop は、実行中のツールの呼び出しを打ち切る(理由はツールのエラーになる。remoteTool.stopped)
	stop context.CancelCauseFunc
}

// close はサーバーを止める。cause が nil でなければ、実行中のツールの呼び出しをその理由で打ち切ってから止める。
func (s *server) close(cause error) error {
	if cause != nil {
		s.stop(cause)
	}
	defer s.stop(nil)
	return s.session.Close()
}

// New は Manager を作る(サーバーはまだ起動しない)。configs は Validate 済みのもの。
// サーバーが1つも無くても作る(画面から最初の1つを足せるように。0034 の決定事項 15)。
func New(configs map[string]ServerConfig, opt Options) *Manager {
	m := &Manager{opt: opt, running: map[serverKey]*server{}}
	m.configs, m.names = sortedConfigs(configs)
	m.transport = m.realTransport
	return m
}

// sortedConfigs は、設定の写しと名前の順を作る(渡した map をあとで変えられても、Manager の中が変わらないように)。
func sortedConfigs(configs map[string]ServerConfig) (map[string]ServerConfig, []string) {
	c := maps.Clone(configs)
	if c == nil {
		c = map[string]ServerConfig{}
	}
	return c, slices.Sorted(maps.Keys(c))
}

// current は、今の設定と名前の順(Update で差し替わるので、使うたびに読む)。
func (m *Manager) current() (map[string]ServerConfig, []string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.configs, m.names
}

// Update は設定を差し替える(画面で MCP のサーバーを足した・変えた・消した。0034 の決定事項 6)。configs は Validate 済みのもの。
//
// 何が変わったら作り直すか:
//
//	足した       … 何もしない(次にそのサーバーを使う送信で起動する。今までと同じ)
//	変えた・消した … 動いていれば、すぐ止める。変えたものは次に使う送信で、新しい設定で起動する
//	変わらない   … 動いたまま(止めると、次の送信で起動し直すのを待つことになるため)
//
// 止めたサーバーのツールを実行中だった送信には、ツールのエラーとして返る(サーバーが落ちたときと同じ扱い。0006)。
// 名前の順は、New と同じく名前で並べる(足したり消したりで並びが変わるのは仕方ないが、それ以外では変えない)。
// 止めたサーバーの名前を返す(ログと画面のお知らせのため)。
func (m *Manager) Update(configs map[string]ServerConfig) (stopped []string) {
	next, names := sortedConfigs(configs)
	m.mu.Lock()
	old := m.configs
	m.configs, m.names = next, names
	var stop []*server
	for k, s := range m.running {
		cfg, ok := next[k.name]
		if ok && cfg.Equal(old[k.name]) {
			continue
		}
		delete(m.running, k)
		stop = append(stop, s)
		if !slices.Contains(stopped, k.name) {
			stopped = append(stopped, k.name)
		}
	}
	m.mu.Unlock()
	slices.Sort(stopped)
	// 止めるのは待たない(標準入力を閉じてから最大 closeWait 待つので、保存の返事を遅らせないため)
	// 実行中のツールに返す理由は、変えたか消したかで分ける(消したサーバーは、もう起動しないため)
	for _, s := range stop {
		_, changed := next[s.key.name]
		go func() {
			if changed {
				s.close(fmt.Errorf("MCP のサーバー %s の設定が変わったので止めました(次の送信で、新しい設定で起動します)", s.key.name))
				log.Infof("MCP %s: 設定が変わったので止めました", s.key.name)
			} else {
				s.close(fmt.Errorf("MCP のサーバー %s を削除したので止めました", s.key.name))
				log.Infof("MCP %s: 削除したので止めました", s.key.name)
			}
		}()
	}
	return stopped
}

// Servers は settings.json(と mcp.json)に書いたサーバーの名前(名前の順)。
func (m *Manager) Servers() []string {
	_, names := m.current()
	return slices.Clone(names)
}

// ServerInfo は、画面で会話ごとにサーバーを選ぶときに出す情報。
type ServerInfo struct {
	Name        string `json:"name"`          // settings.json の名前
	HTTP        bool   `json:"http"`          // url のサーバー(そうでなければ command で起動する stdio のサーバー)
	UsesWorkDir bool   `json:"uses_work_dir"` // ${workdir} を使う(作業フォルダを決めた会話でしか使えない)
}

// Infos は settings.json に書いたサーバーの情報(名前の順)。
func (m *Manager) Infos() []ServerInfo {
	configs, names := m.current()
	out := make([]ServerInfo, 0, len(names))
	for _, name := range names {
		c := configs[name]
		out = append(out, ServerInfo{Name: name, HTTP: c.isHTTP(), UsesWorkDir: c.UsesWorkDir()})
	}
	return out
}

// selected は、names のうち use に入っているもの(名前の順)。知らない名前(settings.json から消したサーバー)は無視する。
func selected(names, use []string) []string {
	var out []string
	for _, name := range names {
		if slices.Contains(use, name) {
			out = append(out, name)
		}
	}
	return out
}

// Start は、作業フォルダ workDir の会話で使うサーバー(use)のうち、まだ動いていないものを起動する。
// 起動したサーバーの名前と、起動できなかったサーバーのエラーを返す(起動できなくても、ほかのサーバーと会話は続けられる)。
// workDir が空なら、${workdir} を使うサーバーは起動しない。会話で選んでいないサーバーも起動しない。
//
// 起動は同時に行い、全部が終わるのを待つ(0068)。サーバーの起動は、子プロセスを立ち上げて初期化のやり取りを済ませるまで
// 数秒かかることがあり、1つずつだと待つ時間が足し算になるため(同時なら、いちばん遅いサーバーの時間で済む)。
// 返す started と errs は名前の順(終わった順にすると、画面とログの順が毎回変わるため)。
func (m *Manager) Start(ctx context.Context, workDir string, use []string) (started []string, errs []error) {
	configs, names := m.current()
	type job struct {
		name string
		key  serverKey
		cfg  ServerConfig
	}
	var jobs []job
	for _, name := range selected(names, use) {
		cfg := configs[name]
		k := serverKey{name: name}
		if cfg.UsesWorkDir() {
			if workDir == "" {
				continue
			}
			k.workDir = workDir
		}
		m.mu.Lock()
		_, ok := m.running[k]
		closed := m.closed
		m.mu.Unlock()
		if ok || closed {
			continue
		}
		jobs = append(jobs, job{name, k, cfg})
	}
	if len(jobs) == 0 {
		return nil, nil
	}

	begin := time.Now()
	results := make([]error, len(jobs)) // jobs と同じ順(名前の順)。goroutine はそれぞれ自分の場所にだけ書く
	var wg sync.WaitGroup
	for i, j := range jobs {
		wg.Go(func() { results[i] = m.startAndKeep(ctx, j.key, j.cfg) })
	}
	wg.Wait()
	for i, j := range jobs {
		if err := results[i]; err != nil {
			errs = append(errs, fmt.Errorf("MCP のサーバー %s を起動できません: %w", j.name, err))
			continue
		}
		started = append(started, j.name)
	}
	if len(started) > 0 {
		// 学習用: 同時に起動すると、合計がいちばん遅いサーバーの時間に近くなる(1つずつなら足し算)
		log.Infof("MCP のサーバー %d つを起動しました(%.1f 秒)", len(started), time.Since(begin).Seconds())
	}
	return started, errs
}

// startAndKeep はサーバーを1つ起動してつなぎ、動いているサーバーの一覧に入れる(アプリを閉じるまで残す)。
func (m *Manager) startAndKeep(ctx context.Context, k serverKey, cfg ServerConfig) error {
	s, err := m.connect(ctx, k, cfg)
	if err != nil {
		return err
	}
	m.mu.Lock()
	if m.closed { // 起動している間にアプリが閉じられた
		m.mu.Unlock()
		s.close(nil)
		return errors.New("アプリを閉じるところなので、起動をやめました")
	}
	if now, ok := m.configs[k.name]; !ok || !now.Equal(cfg) { // 起動している間に、画面で設定を変えた・消した(Update)
		m.mu.Unlock()
		s.close(nil)
		if !ok {
			return errors.New("起動している間にサーバーを削除したので、起動をやめました")
		}
		return errors.New("起動している間に設定が変わったので、起動をやめました(次の送信で、新しい設定で起動します)")
	}
	m.running[k] = s
	m.mu.Unlock()

	// stdio のサーバーが落ちたら、つながりが閉じて Wait が返る。
	// url のサーバーは、リクエストのたびに HTTP でつなぐので、落ちたことはツールの呼び出しが失敗して分かる(broken)
	go func() { m.drop(s, s.session.Wait()) }()
	return nil
}

// ListTools は、サーバーを一時的に起動してツールの一覧を受け取り、すぐ止める。
//
// 設定の画面で、会話で使う前に「このツールは使わない」を決められるようにするため
// (使うツールを決めてから会話で使いたいのに、一度使わないと一覧が分からない、では順番が逆になる)。
// ${workdir} を使うサーバーには、空の一時フォルダを渡す(ツールの一覧はフォルダによらないため。一覧を受け取ったら消す)。
// 動いているサーバーの一覧には入れない(会話のための起動とは別)。
func (m *Manager) ListTools(ctx context.Context, name string) ([]tool.Tool, error) {
	configs, _ := m.current()
	cfg, ok := configs[name]
	if !ok {
		return nil, fmt.Errorf("MCP のサーバー %s は設定(settings.json・mcp.json)にありません", name)
	}
	return m.TryTools(ctx, name, cfg)
}

// TryTools は、設定 cfg のサーバーを一時的に起動してツールの一覧を受け取り、すぐ止める(ListTools と同じ動き)。
// 設定はまだ保存していないものでよい(画面の「試しにつなぐ」。0034 の決定事項 8)。name はツールの名前の頭とログに使う。
func (m *Manager) TryTools(ctx context.Context, name string, cfg ServerConfig) ([]tool.Tool, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	k := serverKey{name: name}
	if cfg.UsesWorkDir() {
		dir, err := os.MkdirTemp("", "aibow-mcp-list-")
		if err != nil {
			return nil, fmt.Errorf("一時フォルダを作れません: %w", err)
		}
		defer os.RemoveAll(dir) // サーバーを止めてから消す(defer は後に書いたものから動く)
		k.workDir = dir
	}
	log.Infof("MCP %s: ツールの一覧を受け取るために、一時的につなぎます", name)
	s, err := m.connect(ctx, k, cfg)
	if err != nil {
		return nil, fmt.Errorf("MCP のサーバー %s を起動できません: %w", name, err)
	}
	defer func() {
		s.close(nil)
		log.Infof("MCP %s: ツールの一覧を受け取ったので止めました", name)
	}()
	return s.tools, nil
}

// connect はサーバーを1つ起動し(url のサーバーなら、つなぎ)、ツールの一覧を受け取る。
func (m *Manager) connect(ctx context.Context, k serverKey, cfg ServerConfig) (*server, error) {
	limit := cfg.startupTimeout()
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	begin := time.Now()
	log.Infof("MCP %s: %s", k.name, cfg.describe(k.workDir))

	// サーバーのエラー出力(stderr)はログに出し、最後の行を覚えておく。起動に失敗したとき、理由はたいていそこに書いてある
	stderr := &lineLogger{prefix: "MCP " + k.name + " (stderr) "}
	t, err := m.transport(k.name, cfg, k.workDir, stderr)
	if err != nil {
		return nil, err
	}
	hint := "command・args を確かめてください"
	if cfg.isHTTP() {
		hint = "url と、サーバーが動いているかを確かめてください"
	}
	fail := func(what string, err error) error {
		return startFailure(ctx, what, hint, limit, stderr, err)
	}
	// 送受信した JSON-RPC のメッセージをログに出す(SDK の LoggingTransport)。Info に id と何を呼んだか、Debug に JSON そのもの。MCP の正体が見える
	t = &mcp.LoggingTransport{Transport: t, Writer: &lineLogger{prefix: "MCP " + k.name + " ", rpc: true}}

	session, err := newClient(m.opt.Version).Connect(ctx, t, nil)
	if err != nil {
		return nil, fail("つなげません", err)
	}
	stopped, stop := context.WithCancelCause(context.Background())
	s := &server{key: k, session: session, stop: stop}
	// つながりが切れた(サーバーが落ちた・再起動した)と分かったら、一覧から外す。次の Start でつなぎ直す
	broken := func(err error) { m.drop(s, err) }
	tools, err := listTools(ctx, k.name, cfg.callTimeout(), session, broken, stopped)
	if err != nil {
		s.close(nil)
		return nil, fail("ツールの一覧を受け取れません", err)
	}
	s.tools = tools

	// どの版の MCP で話すことになったか。2026-07-28 版からは最初の挨拶(initialize)が無くなり、
	// 古い版のサーバーとは、SDK が版を取り決めて挨拶をしてから話す
	ver, info, about := "?", "?", ""
	if r := session.InitializeResult(); r != nil {
		ver = r.ProtocolVersion
		if r.ServerInfo != nil {
			info = r.ServerInfo.Name + " " + r.ServerInfo.Version
		}
		s.instructions = instructionsOf(k.name, r.Instructions)
		if s.instructions != "" {
			about = fmt.Sprintf("・説明 %d 文字", utf8.RuneCountInString(s.instructions))
		}
	}
	log.Noticef("MCP %s: つながりました(%.1f 秒。MCP の版 %s・サーバー %s%s・ツール %d 個: %s)",
		k.name, time.Since(begin).Seconds(), ver, info, about, len(tools), tool.Names(tools))

	return s, nil
}

// maxInstructions は、モデルに渡すサーバーの説明の長さの上限(文字数。0066 の決定事項 1)。Claude Code と同じ。
// 説明は送信のたびにシステムプロンプトに入って会話の上限を使うので、長すぎるものは先頭だけにする
const maxInstructions = 4096

// instructionsOf は、サーバーが渡した説明(MCP の instructions)を、モデルに渡す形にする(前後の空白を落とし、maxInstructions 文字で切る)。
func instructionsOf(name, s string) string {
	s = strings.TrimSpace(s)
	n := utf8.RuneCountInString(s)
	if n <= maxInstructions {
		return s
	}
	log.Warnf("MCP %s: サーバーの説明(%d 文字)のうち、先頭の %d 文字だけをモデルに渡します(説明は送信のたびにプロンプトに入り、会話の上限を使うため)",
		name, n, maxInstructions)
	return strings.TrimSpace(string([]rune(s)[:maxInstructions]))
}

// startFailure は、起動に失敗した理由の文を作る(画面のお知らせに出る)。
// 時間切れなら上限の延ばし方を、サーバーがエラー出力に何か書いていれば、その最後の行を添える
// (ログを見なくても、たいていの原因が分かるように。例: uv の「アクセスが拒否されました」)。
func startFailure(ctx context.Context, what, hint string, limit time.Duration, stderr *lineLogger, err error) error {
	msg := fmt.Sprintf("%s(%s)", what, hint)
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		msg = fmt.Sprintf("起動の上限(%d 秒)までにつながりませんでした。初回はダウンロードや環境の組み立てで時間がかかることがあります"+
			"(settings.json の startupTimeout に秒数を書くと延ばせます)", int(limit.Seconds()))
	}
	if last := stderr.last(); last != "" {
		msg += "。サーバーのエラー出力の最後の行: " + last
	}
	return fmt.Errorf("%s: %w", msg, err)
}

// drop は、つながりが切れたサーバーを一覧から外す(次の Start で起動し直す・つなぎ直す)。
// すでに外していたら(閉じた・つなぎ直した後なら)何もしない。
func (m *Manager) drop(s *server, err error) {
	m.mu.Lock()
	gone := m.running[s.key] == s && !m.closed
	if gone {
		delete(m.running, s.key)
		// Add は mu を持ったまま、closed でないときだけ行う(Close が closed を立ててから Wait するので、Wait より後に Add が来ない)
		m.dropping.Add(1)
	}
	m.mu.Unlock()
	if !gone {
		return
	}
	log.Warnf("MCP %s: サーバーとのつながりが切れました(%v)。次の送信でつなぎ直します", s.key.name, err)
	// 子プロセスが残っていれば止める(Wait から呼ばれたときは、もう閉じている)。
	// 呼び出したツールを待たせないよう別の goroutine で止め、Close がその終わりを待つ
	go func() {
		defer m.dropping.Done()
		s.close(nil)
		log.Infof("MCP %s: つながりが切れたサーバーを止めました", s.key.name)
	}()
}

// newClient は、MCP のクライアント(サーバーにつなぐ側)を作る。settings.json のサーバーと aibow の中のサーバー(local.go)で同じもの。
//
// できることは、ユーザーへの確認(elicitation のフォーム)だけを名乗る(0007 の 5-3。aibow-mcp が書き換える前に差分を見せて確かめるため)。
// SDK の既定は、昔からの名残で「Roots に対応している」とも名乗るが、aibow は Roots を使わず、作業フォルダは起動の引数で渡す。
// filesystem サーバーは、クライアントが Roots に対応していると Roots で受け取ったフォルダを引数のフォルダの代わりに使うので、
// 名乗ると引数の作業フォルダが使われなくなるおそれがある。
// 確認の送り直し(MRTR)は SDK に任せず remoteTool.RunInteractive で書く(確認を待つ時間を、時間の上限に数えないため)。
// 古い版のサーバーがリクエスト(elicitation/create)で聞いてくる形には答えない(ElicitationHandler を渡していないので、SDK がエラーを返す)。
// 進み具合の通知(notifications/progress)は、札で引いたツールの実行中の出力の書き先に渡す(progress.go。0077)
func newClient(version string) *mcp.Client {
	return mcp.NewClient(&mcp.Implementation{Name: "aibow", Version: version}, &mcp.ClientOptions{
		Capabilities:                &mcp.ClientCapabilities{Elicitation: &mcp.ElicitationCapabilities{Form: &mcp.FormElicitationCapabilities{}}},
		MultiRoundTrip:              &mcp.MultiRoundTripOptions{Disabled: true},
		ProgressNotificationHandler: progress.handle,
	})
}

// listTools はサーバーのツールの一覧を受け取り、tool.Tool にする。
func listTools(ctx context.Context, name string, limit time.Duration, session *mcp.ClientSession, broken func(error), stopped context.Context) ([]tool.Tool, error) {
	var tools []tool.Tool
	for t, err := range session.Tools(ctx, nil) { // 一覧が何ページかに分かれていても、全部たどる
		if err != nil {
			return nil, err
		}
		rt, err := newRemoteTool(name, limit, session, t, broken, stopped)
		if err != nil {
			return nil, err
		}
		tools = append(tools, rt)
	}
	return tools, nil
}

// Tools は、作業フォルダ workDir の会話で使う(use)、起動済みのサーバーのツール(サーバーの名前の順)。
// サーバーを起動はしない(画面のメーターの計算などからも呼ばれるため。起動は送信のときの Start)。
func (m *Manager) Tools(workDir string, use []string) []tool.Tool {
	var tools []tool.Tool
	for _, s := range m.runningFor(workDir, use) {
		tools = append(tools, s.tools...)
	}
	return tools
}

// Instructions は、作業フォルダ workDir の会話で使う(use)、起動済みのサーバーの説明(サーバーの名前 → 説明。0066)。
// 説明を渡さなかったサーバーは入れない。Tools と同じく、サーバーを起動はしない。
func (m *Manager) Instructions(workDir string, use []string) map[string]string {
	out := map[string]string{}
	for _, s := range m.runningFor(workDir, use) {
		if s.instructions != "" {
			out[s.key.name] = s.instructions
		}
	}
	return out
}

// runningFor は、作業フォルダ workDir の会話で使う(use)、起動済みのサーバー(サーバーの名前の順)。
// ${workdir} を使うサーバーは、その作業フォルダで起動したもの(作業フォルダが空なら無し)。
func (m *Manager) runningFor(workDir string, use []string) []*server {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []*server
	for _, name := range selected(m.names, use) {
		k := serverKey{name: name}
		if m.configs[name].UsesWorkDir() {
			if workDir == "" {
				continue
			}
			k.workDir = workDir
		}
		if s, ok := m.running[k]; ok {
			out = append(out, s)
		}
	}
	return out
}

// Close は起動したサーバーを全部止める(アプリを閉じるとき)。
// サーバーの標準入力を閉じて自分で終わるのを待ち(MCP の stdio の決まりごと)、終わらなければ止める。
// npx から起動された node のような子プロセスも残さない(commandTransport)。
func (m *Manager) Close() {
	m.mu.Lock()
	m.closed = true
	servers := make([]*server, 0, len(m.running))
	for _, s := range m.running {
		servers = append(servers, s)
	}
	m.running = map[serverKey]*server{}
	m.mu.Unlock()

	// 1つずつ待つと、サーバーの数だけアプリの終わりが遅くなるので、まとめて止める
	var wg sync.WaitGroup
	for _, s := range servers {
		wg.Go(func() {
			if err := s.close(nil); err != nil {
				log.Infof("MCP %s: 止めました(%v)", s.key.name, err)
				return
			}
			log.Infof("MCP %s: 止めました", s.key.name)
		})
	}
	wg.Wait()
	m.dropping.Wait() // つながりが切れて止めている途中のサーバーも、止め終わるまで待つ
}

// realTransport は本物のつなぎ方。command のサーバーは子プロセスとして起動し、url のサーバーには HTTP で話しかける。
func (m *Manager) realTransport(name string, cfg ServerConfig, workDir string, stderr io.Writer) (mcp.Transport, error) {
	if cfg.isHTTP() {
		return httpTransport(cfg), nil
	}
	return commandTransport(cfg, workDir, stderr)
}

// httpTransport は url のサーバーへのつなぎ方(Streamable HTTP)。
//
// aibow → サーバーのメッセージは、1つずつ HTTP の POST で送る。返事は、その POST の応答(JSON か、SSE で何回かに分けて)で返ってくる。
// サーバーから好きなときに知らせを送るための、つなぎっぱなしの GET(standalone SSE)は開かない
// (ツールの一覧が変わった知らせなどは使わないため。つなぎっぱなしの接続を持たないほうが、イントラのプロキシなどで困りにくい)。
func httpTransport(cfg ServerConfig) mcp.Transport {
	client := &http.Client{Transport: headerTransport{headers: cfg.Headers, base: http.DefaultTransport}}
	return &mcp.StreamableClientTransport{Endpoint: cfg.URL, HTTPClient: client, DisableStandaloneSSE: true}
}

// headerTransport は、リクエストに settings.json の headers(API キーなど)を付ける。
type headerTransport struct {
	headers map[string]string
	base    http.RoundTripper
}

func (t headerTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if len(t.headers) > 0 {
		r = r.Clone(r.Context()) // RoundTrip は渡されたリクエストを書き換えてはいけない決まり
		for k, v := range t.headers {
			r.Header.Set(k, v)
		}
	}
	return t.base.RoundTrip(r)
}

// commandTransport は、サーバーを子プロセスとして起動するつなぎ方(stdio)。
//
// SDK の CommandTransport は、閉じるときに「標準入力を閉じる → 待つ → SIGTERM → 止める」(MCP の決まりごと)を行うが、
// Windows では起動したプロセス(npx.cmd を動かす cmd.exe)しか止めないので、その子の node が残ってしまう。
// そこで起動した直後にジョブオブジェクトに入れ(internal/proc)、閉じた後にジョブごと止める。
func commandTransport(cfg ServerConfig, workDir string, stderr io.Writer) (mcp.Transport, error) {
	cmd := cfg.command(workDir)
	// サーバーのエラー出力は、そのサーバーのログ(stdio では、標準出力は MCP のメッセージ専用。ログはエラー出力に出す決まり)
	cmd.Stderr = stderr
	proc.Prepare(cmd)
	return &treeTransport{inner: &mcp.CommandTransport{Command: cmd, TerminateDuration: closeWait}}, nil
}

// treeTransport は、起動したサーバーを子プロセスごとまとめる(proc.Tree)CommandTransport。
type treeTransport struct {
	inner *mcp.CommandTransport
}

func (t *treeTransport) Connect(ctx context.Context) (mcp.Connection, error) {
	conn, err := t.inner.Connect(ctx) // ここで子プロセスが起動する
	if err != nil {
		return nil, err
	}
	tree, err := proc.Attach(t.inner.Command)
	if err != nil {
		conn.Close()
		return nil, err
	}
	return &treeConn{Connection: conn, tree: tree}, nil
}

// treeConn は、閉じた後に、残った子プロセスもまとめて止める。
type treeConn struct {
	mcp.Connection
	tree *proc.Tree
}

func (c *treeConn) Close() error {
	err := c.Connection.Close()
	c.tree.Close()
	return err
}
