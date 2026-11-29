package ui

// web.go: 画面用の HTTP の口(ステップ9。0016 の 3・10・14)。aibow-server が、ブラウザの画面のためにこの口を出す。
//
// デスクトップのアプリでは、Wails が画面と Go の間を仲立ちしている。ここでは同じことを自分で HTTP に書く。
// 何が起きているかを見比べられるように、形を Wails にそろえた:
//
//	                       デスクトップ(Wails)                       ブラウザ(この口)
//	メソッドの呼び出し    ChatService.Send(id, text, files)           POST /_aibow/ui/call/Send   本文 ["<id>", "<text>", null]
//	                      (Wails がメソッドの名前と引数の配列を送る)   返事は戻り値の JSON。error なら 500 と {"error": {"message"}}
//	Go からの知らせ       Wails のイベント(chat・models)              GET /_aibow/ui/events(SSE。event: chat / data: ChatEvent の JSON)
//	停止                  Promise の cancel() → ctx がキャンセル       fetch を止める(AbortController)→ つながりが切れて r.Context() が終わる
//	ツールの確認          confirm のイベント → ConfirmTool             SSE の chat(confirm)→ POST /_aibow/ui/call/ConfirmTool(0024 の 12-1a)
//
// 確認のカードは、送信の長い呼び出しが返る前に届き、その答えは別の呼び出しで返す。会話の仕組みは答えが来るまでループを止めて待つ
// (Wails の中で済んでいたことを、知らせ(SSE)と呼び出し(HTTP)に分けただけ)。送信の呼び出しが切れたら(タブを閉じた)停止と同じ。
//
// 呼べるメソッドは、ブラウザで使うものだけ(browserMethods)。
// サーバーの PC の事情を変えるもの(pcMethods)とツールの扱いの既定を変えるもの(adminToolMethods)は、
// 管理者だけが呼べる(ログインなしの形ではいつも。0016 の 6・0024 の決定事項 21・0046)。
// 呼び出しは reflect で Service のメソッドを名前から探す(Wails のバインディングも、実行のときは同じことをしている)。
//
// 誰の呼び出しかは、aibow-server が渡す係(Who)で決め、メソッドに渡す ctx に入れる(aibow.WithUser。0017 の 12。管理者かも。caller.go)。
// 画面から送られてきた値では決めない(ほかの人のふりができてしまうため)。
//
// SSE(Server-Sent Events)は、HTTP のつながりを開いたままにして、サーバーから「event: 名前\ndata: 中身\n\n」を送り続ける仕組み。
// ブラウザは EventSource で受け取り、切れたら自分でつなぎ直す。生成の途中経過(chat)は、その会話の持ち主がつないでいる画面にだけ送る
// (同じ人の別のタブ・別の PC には送る。0017 の 7)。モデルの読み込みの知らせ(models)は全員に送る。

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"slices"
	"sync"
	"time"
	"uuid"

	"github.com/secondarykey/aibow"
	"github.com/secondarykey/aibow/api"
	"github.com/secondarykey/aibow/log"
	"github.com/secondarykey/aibow/usage"
)

// browserMethods は、ブラウザから呼べる Service のメソッド。
//
// 出さないもの:基本設定の GPU の層数(モデルのタブのモデルごとの層の数で足りる)。
// ツールの扱いの既定を変えるもの(SetToolPolicies・SetToolPolicy・SetGroupPolicy・LoadToolList)は、管理者だけ(adminToolMethods)。
// ブラウザの会話のツールはサーバーの PC で動き、その既定は管理者が決める(0024 の決定事項 3)。
// ServerHost も断るが、口そのものにも出さない(断るだけだと、ブラウザの画面がそれを呼ぶ作りになっても気づけないため)。
var browserMethods = []string{
	// モデルと設定
	"Models", "SwitchModel", "AppSettings", "TryLimits", "ModelSettings", "SetDisplay", "Version",
	// プロファイル
	"Profiles", "CreateProfile", "UpdateProfile", "SaveProfile", "SetProfileArchived", "DeleteProfile", "SetDefaultProfile",
	"ProfileDefaults", "SaveToProfile", "SaveAsProfile", "CopyProfile", "SetProfileShare", "ShareNew",
	// 会話
	"Conversations", "Conversation", "Usage", "NewConversation", "DeleteConversation", "RenameConversation",
	"SetExcluded", "UpdateConversationSettings", "SaveConversationSettings", "SetConversationInactive",
	// 本文で探す(0072。自分の会話だけ。持ち主は保存先が絞る)
	"SearchMessages",
	// 会話の共有と管理者が読む(0018 の 11-2。管理者かは保存先が確かめる)
	"SetConversationShare", "SharedConversations", "UserConversations", "Directory", "ReadConversation", "CopyShared",
	// グループ(0031。管理者か、メンバーを変えるならそのグループの長かは保存先が確かめる)
	"CreateGroup", "RenameGroup", "DeleteGroup", "SetGroupMember", "SetGroupLeader",
	// 送信(生成が終わるまで返らない長い呼び出し。経過は SSE の chat で送る)
	"Send", "Regenerate", "Resend", "Compact", "StopSummary",
	// ファイルを読み込む(0030)。送信の前に、入力欄で読み込んだファイルを確かめて数える・送ったファイルを捨てる
	"CheckFile", "DiscardFile",
	// 会話のツール(0024 の 12-1a)。この会話で使うか(会話の設定)と、実行前の確認への答え。
	// 確認のカードは SSE の chat(confirm)で届き、答えは ConfirmTool で返す。つなぎ直したら PendingConfirm で取り直す
	"ToolStates", "MCPServers", "ConfirmTool", "PendingConfirm",
	// ツールの扱いの既定(設定の画面の「ツール」。0024 の 12-1b)。誰でも見られる(変えるのは adminToolMethods)
	"ToolPrefs", "ToolDefaults", "BuiltinTools",
	// サーバーのワークスペースの名前とフォルダの名前(パスは返さない。配るプロファイルで選ぶ。0065)
	"ServerWorkspaces", "ServerWorkspacesUsable",
}

// pcMethods は、サーバーの PC の事情を変えるメソッド(モデルのタブ。0015 の 8-4)。管理者だけが呼べる
// (Caller.ManagesPC。ログインなしの形ではいつも。0046)。ほかの人は、サーバーの PC の上から開いた画面でも 403。
var pcMethods = []string{"UnloadModel", "SetModelGPULayers", "ModelPlaces", "AddModelPlace", "RemoveModelPlace", "SetModelEnabled"}

// adminToolMethods は、ツールの扱いの既定を変えるメソッド(設定の画面の「ツール」。0024 の決定事項 21)。
// サーバー全体の既定(server-tools.json)を変え、一覧の読み直しはサーバーの PC で MCP のサーバーを起動するので、pcMethods と同じ人だけが呼べる。ほかの人は 403。
var adminToolMethods = []string{"SetToolPolicies", "SetToolPolicy", "SetGroupPolicy", "LoadToolList"}

// adminLogMethods は、aibow-server のログのレベルを見る・変える・ログファイルの場所を見るメソッド(管理の画面の「ログ」。0052)。pcMethods と同じ人だけが呼べる。ほかの人は 403。
var adminLogMethods = []string{"ServerLogLevel", "SetServerLogLevel", "ServerLogFile"}

// adminServerMethods は、aibow-server の並列数・作業領域・サーバーのワークスペースを見る・変えるメソッド(管理の画面。0061・0065)。
// server.json に書き、サーバーのワークスペースはサーバーの PC の任意のフォルダをモデルに読み書きさせる設定なので、pcMethods と同じ人だけが呼べる。ほかの人は 403。
var adminServerMethods = []string{"ServerSettings", "SaveServerSettings", "AddServerWorkspace", "SaveServerWorkspace", "RemoveServerWorkspace"}

// adminOnly は、管理者だけが呼べるメソッドと、ほかの人に断るときの文。
var adminOnly = map[string]string{}

func init() {
	for _, name := range pcMethods {
		adminOnly[name] = "この操作(モデルを降ろす・GPU の層数・モデルの置き場所)は、管理者だけができます"
	}
	for _, name := range adminToolMethods {
		adminOnly[name] = "ツールの扱いの既定は、管理者だけが変えられます"
	}
	for _, name := range adminLogMethods {
		adminOnly[name] = serverLogOnly
	}
	for _, name := range adminServerMethods {
		adminOnly[name] = serverConfigOnly
	}
}

// Who は、リクエストを送ってきた人を決める係(aibow-server が渡す)。決められなければエラー(401 で断る)。
type Who func(r *http.Request) (Caller, error)

// Handler は、画面用の口(/_aibow/ui/ の下)を返す。ev は New に Notify として渡したもの(SSE で送る)。who は利用者を決める係。
func Handler(s *Service, ev *Events, who Who) http.Handler {
	methods := map[string]reflect.Value{}
	v := reflect.ValueOf(s)
	for _, name := range slices.Concat(browserMethods, pcMethods, adminToolMethods, adminLogMethods, adminServerMethods) {
		m := v.MethodByName(name)
		if !m.IsValid() {
			panic("ui.Service に " + name + " がありません(browserMethods・pcMethods・adminToolMethods・adminLogMethods・adminServerMethods を直してください)")
		}
		methods[name] = m
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /_aibow/ui/call/{method}", func(w http.ResponseWriter, r *http.Request) {
		name := r.PathValue("method")
		m, ok := methods[name]
		if !ok {
			writeError(w, http.StatusNotFound, "ブラウザからは呼べないメソッドです: "+name)
			return
		}
		c, err := who(r)
		if err != nil {
			writeError(w, http.StatusUnauthorized, err.Error())
			return
		}
		if msg, ok := adminOnly[name]; ok && !c.ManagesPC() {
			log.Warnf("管理者だけのメソッドなので断りました: %s(%s)", name, callerLabel(c, r))
			writeError(w, http.StatusForbidden, msg)
			return
		}
		// 道の付箋は、ここから始まる生成をブラウザの会話として使用量に記録するため(0033)
		ctx := usage.WithRoute(withCaller(aibow.WithUser(r.Context(), c.ID), c), usage.RouteBrowser)
		call(w, r.WithContext(ctx), name, m)
	})
	mux.HandleFunc("GET /_aibow/ui/events", func(w http.ResponseWriter, r *http.Request) {
		c, err := who(r)
		if err != nil {
			writeError(w, http.StatusUnauthorized, err.Error())
			return
		}
		ev.serve(w, r, c.ID)
	})
	mux.HandleFunc("/_aibow/ui/", func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusNotFound, "このパスはありません: "+r.Method+" "+r.URL.Path+
			"(あるのは POST /_aibow/ui/call/{メソッド}・GET /_aibow/ui/events です)")
	})
	return mux
}

var (
	typeContext = reflect.TypeFor[context.Context]()
	typeError   = reflect.TypeFor[error]()
)

// call は、本文の JSON の配列を引数にしてメソッドを呼び、戻り値を JSON で返す。
// 最初の引数が context.Context なら、リクエストの context を渡す(つながりが切れたら止まる。Wails の停止と同じ意味。利用者も入っている)。
func call(w http.ResponseWriter, r *http.Request, name string, m reflect.Value) {
	var raw []json.RawMessage
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, aibow.MessageMaxBytes)).Decode(&raw); err != nil {
		writeError(w, http.StatusBadRequest, name+" の引数が読めません(本文は JSON の配列で書いてください): "+err.Error())
		return
	}
	t := m.Type()
	var args []reflect.Value
	first := 0
	if t.NumIn() > 0 && t.In(0) == typeContext {
		args = append(args, reflect.ValueOf(r.Context()))
		first = 1
	}
	if len(raw) != t.NumIn()-first {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("%s の引数は %d 個です(%d 個ありました)", name, t.NumIn()-first, len(raw)))
		return
	}
	for i, a := range raw {
		p := reflect.New(t.In(first + i))
		if err := json.Unmarshal(a, p.Interface()); err != nil {
			writeError(w, http.StatusBadRequest, fmt.Sprintf("%s の %d 番目の引数が読めません: %v", name, i+1, err))
			return
		}
		args = append(args, p.Elem())
	}

	out := m.Call(args)
	// 戻り値は () / (error) / (T) / (T, error) のどれか(Wails のバインディングと同じ約束)
	var result any
	for _, o := range out {
		if o.Type() == typeError {
			if !o.IsNil() {
				writeError(w, http.StatusInternalServerError, o.Interface().(error).Error())
				return
			}
			continue
		}
		result = o.Interface()
	}
	writeJSON(w, http.StatusOK, result)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

// writeError は、aibow-server の OpenAI 互換の口と同じ形のエラー({"error": {"message", "type"}})を返す。
func writeError(w http.ResponseWriter, status int, msg string) {
	typ := "server_error"
	if status < 500 {
		typ = "invalid_request_error"
	}
	writeJSON(w, status, map[string]any{"error": map[string]string{"message": msg, "type": typ}})
}

// ---- SSE ------------------------------------------------------------------------------------

// Events は、Go から画面への知らせを、SSE でブラウザに送る係(Notifier)。
type Events struct {
	mu   sync.Mutex
	subs map[chan sseEvent]uuid.UUID // つないでいる画面 → その画面の利用者
}

type sseEvent struct {
	name string
	data []byte
}

// eventBuffer は、1つのブラウザに送り切れずに溜めておける知らせの数。
// 生成中は答えの断片が1トークンごとに来るので、少し多めにする。溢れたら、そのつながりを切る(ブラウザはつなぎ直す)。
// 黙って捨てると、答えの途中が抜けたまま気づけないため
const eventBuffer = 1024

// keepAlive は、何も送らないときに送るコメント行の間隔(途中の機器やブラウザに、つながりを切られないように)。
const keepAlive = 15 * time.Second

// NewEvents は、まだ誰もつないでいない係を作る。
func NewEvents() *Events {
	return &Events{subs: map[chan sseEvent]uuid.UUID{}}
}

// Chat は chat イベントを、ctx の利用者がつないでいる画面にだけ送る。
// 利用者が分からなければ送らない(ほかの人の画面に、会話の中身を流さないため)。
func (e *Events) Chat(ctx context.Context, ev aibow.ChatEvent) {
	user, ok := aibow.UserOf(ctx)
	if !ok {
		log.Errorf("誰の会話かが分からないので、画面に知らせません(会話 %s の %s)", ev.ConversationID, ev.Type)
		return
	}
	e.send(ChatEventName, ev, &user)
}

// ModelLoaded は models イベントを、つないでいる画面全部に送る(中身は無い)。
func (e *Events) ModelLoaded() { e.send(ModelsEventName, nil, nil) }

// send は知らせを送る。to が nil なら全員、そうでなければその利用者の画面だけ。
func (e *Events) send(name string, v any, to *uuid.UUID) {
	data, err := json.Marshal(v)
	if err != nil {
		log.Errorf("画面への知らせ %s を JSON にできません: %v", name, err)
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	for ch, user := range e.subs {
		if to != nil && user != *to {
			continue
		}
		select {
		case ch <- sseEvent{name: name, data: data}:
		default:
			log.Warnf("ブラウザが知らせを受け取り切れないので、つながりを切ります(溜まった知らせ %d 件。ブラウザはつなぎ直します)", eventBuffer)
			delete(e.subs, ch)
			close(ch)
		}
	}
}

func (e *Events) subscribe(user uuid.UUID) chan sseEvent {
	ch := make(chan sseEvent, eventBuffer)
	e.mu.Lock()
	e.subs[ch] = user
	n := len(e.subs)
	e.mu.Unlock()
	log.Infof("ブラウザが知らせ(SSE)につながりました(つないでいる数: %d)", n)
	return ch
}

func (e *Events) unsubscribe(ch chan sseEvent) {
	e.mu.Lock()
	if _, ok := e.subs[ch]; ok {
		delete(e.subs, ch)
		close(ch)
	}
	n := len(e.subs)
	e.mu.Unlock()
	log.Infof("ブラウザの知らせ(SSE)のつながりが切れました(つないでいる数: %d)", n)
}

// serve は GET /_aibow/ui/events。つながりが切れるまで(ブラウザを閉じた・aibow-server を止めた)返らない。user はつないできた人。
func (e *Events) serve(w http.ResponseWriter, r *http.Request, user uuid.UUID) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, "このつながりでは SSE を送れません")
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(http.StatusOK)
	// 先に受け取る側に入ってから、つながったことを最初のコメント行で知らせる(ブラウザの EventSource は、これで open になる)。
	// 逆にすると、知らせてから入るまでの間の知らせを取りこぼす
	ch := e.subscribe(user)
	defer e.unsubscribe(ch)
	fmt.Fprint(w, ": connected\n\n")
	flusher.Flush()

	tick := time.NewTicker(keepAlive)
	defer tick.Stop()
	var b bytes.Buffer
	for {
		select {
		case ev, ok := <-ch:
			if !ok {
				return // 受け取り切れずに切られた
			}
			b.Reset()
			fmt.Fprintf(&b, "event: %s\ndata: %s\n\n", ev.name, ev.data)
			if _, err := w.Write(b.Bytes()); err != nil {
				return
			}
			flusher.Flush()
		case <-tick.C:
			if _, err := fmt.Fprint(w, ": ping\n\n"); err != nil {
				return
			}
			flusher.Flush()
		case <-r.Context().Done():
			return
		}
	}
}

// callerLabel は、ログに出す相手(名前が分かれば「名前・アドレス」。0046 の決定事項 9)。
func callerLabel(c Caller, r *http.Request) string {
	if c.Name != "" {
		return c.Name + "・" + api.RemoteHost(r)
	}
	return api.RemoteHost(r)
}
