package aibow

// store.go: 会話を保存する先の「約束」(interface)。
//
// 会話の仕組み(conversation.go)は、保存先が SQLite かどうかを知らない。
// ここに書いたメソッドを持っていれば何でもよい。本物は store パッケージの SQLite、
// テストではメモリ上の保存先(memstore_test.go)を使う。
// こうしておくと、会話の仕組みのテストに DB ファイルがいらない。
//
// 保存先は利用者ごとに分かれている(0017)。誰のものを読み書きするかは ctx で渡す(user.go)。

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"time"
	"uuid"

	"github.com/secondarykey/aibow/config"
	"github.com/secondarykey/aibow/engine"
	"github.com/secondarykey/aibow/format"
	"github.com/secondarykey/aibow/tool"
)

// Store は会話・プロファイル・設定の保存先。
//
// どのメソッドも最初に ctx を受け取る。会話・発言・要約・プロファイル・人ごとの設定は、ctx に入っている利用者(UserOf。user.go)のものだけを
// 読み書きする(ほかの人の会話の ID を渡されても、無いものとして ErrNotFound などを返す)。アプリ全体の設定は利用者によらない(0017 の 6)。
// ctx はもう1つ、止めるためにも使う(保存先が HTTP の向こうにあるとき。0017 の 11)。
type Store interface {
	// ListConversations は会話の一覧を、更新の新しい順に返す(発言は含まない)。
	ListConversations(ctx context.Context) ([]Conversation, error)
	// Conversation は会話1つと、その発言を古い順に返す。無ければ ErrNotFound。
	Conversation(ctx context.Context, id uuid.UUID) (Conversation, []StoredMessage, error)
	// ConversationOnly は会話の行だけを返す(発言・ファイル・要約は読まない。共有の相手の名前は読む)。無ければ ErrNotFound。
	// 名前の変更・設定の保存のように、会話の行しか使わないところで使う(発言が多い会話や画像の付いた会話でも軽いように。0068)
	ConversationOnly(ctx context.Context, id uuid.UUID) (Conversation, error)
	CreateConversation(ctx context.Context, c Conversation) error
	// UpdateConversation はタイトル・設定・プロファイル・更新日時を書き換える。無ければ ErrNotFound。
	UpdateConversation(ctx context.Context, c Conversation) error
	// TouchConversation は発言が増えたときに呼ぶ。更新日時を at にし、タイトルが空のときだけ autoTitle を入れる。
	// 会話を丸ごと書き戻さないのは、生成中に画面で変えたタイトルや設定を古い値で上書きしないため。無ければ ErrNotFound。
	TouchConversation(ctx context.Context, id uuid.UUID, at time.Time, autoTitle string) error
	// DeleteConversation は会話を消す。発言もいっしょに消える。
	DeleteConversation(ctx context.Context, id uuid.UUID) error
	// AddMessage は発言を1件足す。会話が無ければ ErrNotFound。
	AddMessage(ctx context.Context, m StoredMessage) error
	// SetMessagesExcluded は発言の「モデルに渡さない」の印を変える(0011)。会話の中の発言の ID を渡す
	SetMessagesExcluded(ctx context.Context, ids []uuid.UUID, excluded bool) error
	// SetMessagesElided は発言に「省略して渡す」の印を付ける(今の組の中の compact。0040)。会話の中の発言の ID を渡す。印は外さない
	SetMessagesElided(ctx context.Context, ids []uuid.UUID) error
	// DeleteMessages は発言を消す(最後の返事を作り直す・最後の発言を直して送り直す。0011)
	DeleteMessages(ctx context.Context, ids []uuid.UUID) error
	// DiscardFile は、発言に付けたファイルの中身を消し、捨てた印を付ける(名前と種類は残す。0030 の決定事項 27)。
	// 自分の会話のファイルでなければ ErrNotFound
	DiscardFile(ctx context.Context, id uuid.UUID) error
	// SearchMessages は、自分の会話の質問と答え(role が user と assistant の文。思考は q.Thinking のときだけ)から、語を含む発言を
	// 新しい順に q.Limit 件まで返す(0072。search.go)。ツールの結果・読み込んだファイル・要約・共有された会話は探さない。語が空なら空。
	// 保存先が検索を知らない(古い aibow-server)なら ErrSearchUnsupported
	SearchMessages(ctx context.Context, q SearchQuery) ([]SearchHit, error)

	// AddCompaction は要約を1件保存する(compact の summary)。会話が無ければ ErrNotFound。
	AddCompaction(ctx context.Context, c Compaction) error
	// Compactions は会話の要約を古い順に返す。モデルに渡すのは最新の1件だけで、古いものは画面の区切りに使う。
	Compactions(ctx context.Context, conv uuid.UUID) ([]Compaction, error)

	// ListProfiles はプロファイルを、しまったものも含めて作った順に返す(0014)。
	ListProfiles(ctx context.Context) ([]Profile, error)
	// Profile はプロファイル1つを返す。無ければ ErrProfileNotFound。
	Profile(ctx context.Context, id uuid.UUID) (Profile, error)
	CreateProfile(ctx context.Context, p Profile) error
	// UpdateProfile は名前・値・決まり・しまったか・更新日時を書き換える。無ければ ErrProfileNotFound。
	UpdateProfile(ctx context.Context, p Profile) error
	// DeleteProfile はプロファイルを消す。そのプロファイルから作った会話があれば消さずに ErrProfileInUse。
	DeleteProfile(ctx context.Context, id uuid.UUID) error
	// ProfileUseCounts は、プロファイルごとの、全員がそこから作った会話の数(0059 の決定事項 15。管理の画面で配布プロファイルを消せるかを見せる)。
	// 管理者でなければ空(ほかの人の会話の使い方は見せない)。0 のプロファイルは入らない
	ProfileUseCounts(ctx context.Context) (map[uuid.UUID]int, error)
	// ---- 会話の共有(0018 の 11-2)。ほかの人の会話は、ここの読むだけのメソッドでだけ読める
	// (上の会話のメソッドは、今までどおり自分の会話だけを読み書きする。書き込めないことを、メソッドの分け方で守る)。
	//
	// SetConversationShare は、自分の会話の共有の範囲と相手(人の名前 with・グループの名前 groups。0031)を変える。自分の会話でなければ ErrNotFound
	SetConversationShare(ctx context.Context, id uuid.UUID, share string, with, groups []string) error
	// SharedConversations は、自分に共有された(全員か自分が相手の)ほかの人の会話の一覧(更新の新しい順)
	SharedConversations(ctx context.Context) ([]ConversationRef, error)
	// UserConversations は、利用者 name の会話の一覧(管理者だけ。ほかは ErrNotAdmin)
	UserConversations(ctx context.Context, name string) ([]ConversationRef, error)
	// ReadConversation は、ほかの人の会話を読む(共有されているか、管理者)。読めなければ ErrNotFound(あることも見せない)
	ReadConversation(ctx context.Context, id uuid.UUID) (SharedRead, error)
	// SetConversationInactive は、会話の一覧での「非アクティブ」の印を付ける / 外す(0055)。印は付けた人の一覧にだけ効く。
	// 付けられるのは自分の会話と、自分に共有された会話。ほかは ErrNotFound。ListConversations と SharedConversations が印を載せる
	SetConversationInactive(ctx context.Context, id uuid.UUID, inactive bool) error
	// Directory は、共有の相手に選べる人(名前と表示名)とグループ(メンバーと長。0031)。ログインした人なら誰でも。ログインなしの形の利用者は入れない
	Directory(ctx context.Context) (Directory, error)

	// ---- グループ(0031 の段4)。作る・名前を変える・消す・長を決めるは管理者だけ(ほかは ErrNotAdmin)。
	// メンバーを足す・外すは、管理者か、そのグループの長(ほかは ErrNotGroupLeader)。判定は保存先の1か所(SQLite なら groupEditable)。
	//
	// CreateGroup はグループを作る。同じ名前があれば ErrGroupExists
	CreateGroup(ctx context.Context, name string) (Group, error)
	// RenameGroup はグループの名前を変える。無ければ ErrNotFound、同じ名前があれば ErrGroupExists
	RenameGroup(ctx context.Context, id uuid.UUID, name string) error
	// DeleteGroup はグループを消す。そのグループへの共有と配るも消え、相手がだれもいなくなった会話・プロファイルは非公開(配らない)になる(決定事項 28)
	DeleteGroup(ctx context.Context, id uuid.UUID) error
	// SetGroupMember は利用者 user(名前)をグループに足す / 外す。外すと長でもなくなる(決定事項 30)
	SetGroupMember(ctx context.Context, id uuid.UUID, user string, member bool) error
	// SetGroupLeader はメンバー user を長にする / 外す。メンバーでなければエラー
	SetGroupLeader(ctx context.Context, id uuid.UUID, user string, leader bool) error

	// SetProfileShare は、プロファイルを配る範囲と相手(人の名前 with・グループの名前 groups)を変える(0018 の 11-1・0031)。管理者でなければ ErrNotAdmin。
	//
	// 誰に何が見えて、誰が変えられるかは、保存先が1か所で決める(SQLite なら WHERE の条件。0018 の「学ぶこと」の認可):
	//   - 読める:自分のもの・全員に配られたもの・自分に配られたもの・(管理者なら)配られたもの全部。
	//     Profile(id) だけは、自分がそのプロファイルから作った会話があれば、配られなくなっても読める(Withdrawn。決まりを引き続けるため)
	//   - 変えられる:自分の配っていないもの・(管理者なら)配られたもの。ほかは ErrProfileReadOnly
	SetProfileShare(ctx context.Context, id uuid.UUID, share string, with, groups []string) error

	// AppSetting はアプリ全体の設定(利用者によらないもの)を1つ読む。まだ保存されていなければ ok=false。
	AppSetting(ctx context.Context, key string) (value string, ok bool, err error)
	SetAppSetting(ctx context.Context, key, value string) error
	// UserSetting は利用者ごとの設定(表示の設定・新しい会話で最初に選ばれるプロファイル)を1つ読む。まだ保存されていなければ ok=false(0017 の 6)。
	UserSetting(ctx context.Context, key string) (value string, ok bool, err error)
	SetUserSetting(ctx context.Context, key, value string) error
}

// OriginCLI は、aibow-cli で作った会話の Conversation.Origin(0074)。
// aibow-cli はツール・MCP のサーバー・フォルダをその回の引数で決めるので、画面で開いても同じツールでは続かない。画面はそれを印で知らせる
const OriginCLI = "aibow-cli"

// ErrNotFound は、指定した会話が保存先に無いときのエラー。
var ErrNotFound = errors.New("会話が見つかりません(削除された可能性があります)")

// Conversation は会話1つ。発言の列は StoredMessage として別に持つ。
type Conversation struct {
	ID       uuid.UUID            `json:"id"` // UUIDv7。作った順に並ぶ
	Title    string               `json:"title"`
	Settings ConversationSettings `json:"settings"`
	// ProfileID は、どのプロファイルから作ったか(0014)。値は作るときに写したので、ここから引くのは決まりだけ(ステップ 7 の 3)。
	// 空(ゼロ)はプロファイルを持たない会話(この機能より前に作った会話。起動したときに PrepareProfiles で紐づける)
	ProfileID uuid.UUID `json:"profile_id"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
	// Origin は、どこで作った会話か(0074)。空はアプリ・ブラウザ、OriginCLI は aibow-cli。作るときにだけ書き、UpdateConversation では変わらない
	Origin string `json:"origin,omitempty"`
	// 共有(0018 の 11-2)。Share は共有の範囲(ShareNone 非公開 / ShareAll 全員 / ShareUsers 指定した人。プロファイルと同じ値)、
	// ShareWith は相手の名前(会話1つを読んだときだけ入る)。変えるのは SetConversationShare(UpdateConversation では変わらない)
	Share     string   `json:"share,omitempty"`
	ShareWith []string `json:"share_with,omitempty"`
	// ShareGroups は相手のグループの名前(0031。ShareWith と同じく会話1つを読んだときだけ入る)
	ShareGroups []string `json:"share_groups,omitempty"`
	// Inactive は、一覧を見ている人がこの会話を非アクティブにしたか(0055。会話の一覧で読んだときだけ入る)。
	// 会話の中身ではなく一覧での見せ方の属性なので、UpdateConversation では変わらない(変えるのは SetConversationInactive)
	Inactive bool `json:"inactive,omitempty"`
}

// ConversationRef は、ほかの人の会話の一覧の1件(共有された会話・管理者が見る人の会話。0018 の 11-2)。中身は ReadConversation で読む。
type ConversationRef struct {
	ID        uuid.UUID `json:"id"`
	Title     string    `json:"title"`
	OwnerName string    `json:"owner_name"`
	// OwnerDisplay は持ち主の表示名(0031。空ならログインの名前を出す)
	OwnerDisplay string    `json:"owner_display,omitempty"`
	UpdatedAt    time.Time `json:"updated_at"`
	// Share はその会話の共有の範囲(0031 の決定事項 17)。共有された会話の一覧では、ShareUsers なら自分あて(指定した人に入っている)、
	// ShareAll なら全員に共有されたもの
	Share string `json:"share,omitempty"`
	// ToMe・Groups は、自分に見えている理由(0055 の決定事項 23。共有された会話の一覧だけで入る)。
	// ToMe は自分が直接の相手、Groups は自分がメンバーで相手に入っているグループの名前(名前の順)。両方あてはまれば両方入る。
	// 範囲が ShareAll のときは Share で分かるので入れない
	ToMe   bool     `json:"to_me,omitempty"`
	Groups []string `json:"groups,omitempty"`
	// Inactive は、自分がこの会話を非アクティブにしたか(0055。共有された会話の一覧だけで入る)
	Inactive bool `json:"inactive,omitempty"`
}

// UserRef は、共有の相手に選べる利用者1人(0031)。DisplayName は表示名(空ならログインの名前を出す)
type UserRef struct {
	Name        string `json:"name"`
	DisplayName string `json:"display_name,omitempty"`
}

// Directory は、共有の相手に選べる人とグループ(0031 の決定事項 13・29。全員を一度に渡し、画面で絞る)
type Directory struct {
	Users  []UserRef `json:"users"`
	Groups []Group   `json:"groups"`
}

// Group はグループ1つ(0031 の段4)。管理者が作り、利用者を入れる。1人が複数のグループに入れる。グループの中にグループは入れない。
// 共有の相手にグループを選ぶと、そのときのメンバーではなく「グループ」として覚える(あとから入った人にも見え、抜けた人には見えなくなる。決定事項 26)
type Group struct {
	ID      uuid.UUID `json:"id"`
	Name    string    `json:"name"`
	Members []string  `json:"members"` // メンバーのログインの名前(名前の順)
	Leaders []string  `json:"leaders"` // 長(メンバーの中から管理者が決める。決定事項 30)
	// Conversations・Profiles は、このグループに共有されている会話・配られているプロファイルの数
	// (グループを消すとき・長が人を足すときの確かめの文。決定事項 28・33)
	Conversations int `json:"conversations"`
	Profiles      int `json:"profiles"`
}

// SharedRead は、ほかの人の会話を読んだもの(読むだけ。0018 の 11-2)。
type SharedRead struct {
	Conversation Conversation    `json:"conversation"`
	Messages     []StoredMessage `json:"messages"`
	Compactions  []Compaction    `json:"compactions"`
	OwnerName    string          `json:"owner_name"`
	OwnerDisplay string          `json:"owner_display,omitempty"` // 持ち主の表示名(0031)
	// ByAdmin は、共有されていないが管理者として読んだ(読んだことをログに残す。決定事項 1)
	ByAdmin bool `json:"by_admin"`
	// ToMe・Groups は、自分に見えている理由(ConversationRef と同じ。0055)。管理者として読んだときは入れない(共有されていないので)
	ToMe   bool     `json:"to_me,omitempty"`
	Groups []string `json:"groups,omitempty"`
	// ReaderName は読んだ人(ctx の利用者)の名前(ログに書くため)
	ReaderName string `json:"reader_name"`
}

// ConversationSettings は会話ごとの設定。変えると次の送信から効く。
//
// 会話を作るときは「新しい会話の既定」(プロファイルの値。profile.go)の写しから始まる。写しなので、既定をあとで変えても今ある会話は変わらない。
// 古い会話の JSON に max_tokens(返事の上限の昔の名前)が残っていても、読むときに無視される。
type ConversationSettings struct {
	// Model はこの会話のモデル(models の目録の ID。0014 の 3)。モデルは VRAM に1つしか載らないので、
	// 送信(今すぐ要約・作り直すも)の前に、読み込んでいるモデルと違えば読み直す(Conversations.ensureWorkspace)。
	// 会話を開いただけでは読み直さない(一覧を見て回るだけで読み直しが続かないように)。
	// 空はこの機能より前の会話(起動したときに FillMissingModels で、最後に使ったモデルを写す)
	Model           string  `json:"model"`
	System          string  `json:"system"`           // システムプロンプト。空なら付けない
	Temperature     float64 `json:"temperature"`      // 0 なら毎回一番点数の高いトークンを選ぶ
	Think           bool    `json:"think"`            // 思考させるか
	PresencePenalty float64 `json:"presence_penalty"` // 同じ言葉を繰り返しにくくする強さ。0 で無効
	Compact         string  `json:"compact"`          // 会話の上限を超えたときの方式: none / truncate / summary
	// 利用者が気にするのは「会話をどれだけ続けられるか」なので、それを直接設定させる。
	// 作業領域(KV キャッシュの置き場)の大きさは、この2つの合計を aibow が計算して確保する(ContextSize)。
	// 作業領域はエンジンに1つだけなので、大きさの違う会話に送信するときに作り直す(Conversations.ensureWorkspace。0009)。
	// 0 はこの機能より前に作った会話(起動したときに FillMissingLimits で既定の値を写す)
	HistoryTokens int `json:"history_tokens"` // 会話の上限: モデルに渡す文字列のトークン数の上限。compact の基準
	ReplyTokens   int `json:"reply_tokens"`   // 返事の上限: 1回の返事で生成するトークン数の上限(思考 + 答え)
	// (以前の「ツールを使う」(tools)は 0006 で無くした。ツールを使うかは、設定の画面の「ツール」(tools.json)と、
	// 会話で使う MCP のサーバーだけで決める。保存済みの会話の JSON に残っている tools は、読むときに無視される)
	//
	// Workspace はワークスペース(この PC の workspaces.json に登録したフォルダの組。0035)の ID。空なら決めていない。
	// 決めた会話では、そのフォルダの中のファイルを扱うツール(tool.Files)とコマンドのツールをモデルに出す。
	// パスは PC のものなので会話には置かず、ID だけを持つ(別の PC で開くと、その ID が無いのでフォルダのツールを出さない)。
	// 新しい会話の既定には入れない(前の会話のフォルダを引き継いで、別のフォルダを書き換えてしまうのを防ぐため)
	Workspace string `json:"workspace,omitempty"`
	// Worktree は、ワークスペースのメインのフォルダ(Git のリポジトリのとき)を、会話ごとの worktree で書き換えるか(0039)。
	// 入力欄の上の切り替えで選ぶ。入れた会話では、最初に書き換えるツールを実行する前に worktree を作り、
	// メインのフォルダをそこに置き換える。作った worktree との結び付けは PC の手元(workspaces.json)に持つ。
	// 新しい会話の既定には入れない(ワークスペースと同じく、会話ごとに選ぶ)
	Worktree bool `json:"worktree,omitempty"`
	// WorktreeName は、worktree のブランチとフォルダの名前に使う英語の短い名前(fix-login-error など。0039)。
	// 最初の送信でモデルに書かせて残し、会話の設定の画面で直せる(worktreename.go)。空なら会話の ID の末尾だけを使う。
	// 変えるのは SetWorktreeName だけ(UpdateSettings は保存してある値のままにする)
	WorktreeName string `json:"worktree_name,omitempty"`
	// WorkDir は、ワークスペースより前の作業フォルダ(絶対パス)。もう使わない。
	// 起動したときに、この PC にあるパスならワークスペースに移して空にする(Conversations.MigrateWorkDirs)。
	// この PC に無いパスは、そのまま残す(そのパスのある PC で起動したときに、そちらで移せるように)。画面からは変えられない
	WorkDir string `json:"work_dir,omitempty"`
	// MCPServers は、この会話で使う MCP のサーバー(settings.json の名前)。選んでいないサーバーはモデルに見せず、起動もしない。
	// ツールの説明は毎回プロンプトに入るので、全部を載せると会話の上限を食い尽くす(Blender だけで 26 個)。
	// 新しい会話では、設定の画面の「ツール」で使うにしているサーバーを最初から選ぶ(Conversations.Defaults)
	MCPServers []string `json:"mcp_servers"`
	// BuiltinOff は、この会話で組み込みのツール(aibow の中で動くツール)を使わないか。
	// 入力欄の上の「この会話のツール」で外したとき。新しい会話では使う(設定の画面の「ツール」で組み込みを使うにしていれば)
	BuiltinOff bool `json:"builtin_off,omitempty"`
	// ToolPolicies は、この会話だけのツールの扱いの上書き(ツールのモデルに見せる名前 → 使う / 使わない / 確認する / 確認しない)。
	// PC の既定(tools.json)より優先する。会話を消せば一緒に消える(config の toolprefs.go)。
	// 画面(会話の設定の画面の「ツール」)で変えるのは、使う(on)/ 使わない(off)だけ
	ToolPolicies map[string]config.ToolPolicy `json:"tool_policies,omitempty"`
	// CommandRules は、この会話で run_command のコマンドの頭ごとに決めた扱い(許可の文字列 `go test *` → allow / off。0076)。
	// 確認のカードの「今後も同じ答えにする」の「この会話の間」で足す(SetCommandRules)。ツールの名前ごとの ToolPolicies とは別の欄にする
	// (run_command を全部許すのではなく、頭が当たるコマンドだけを許すため)。会話の設定の画面では消すだけ(足せない)
	CommandRules map[string]config.ToolPolicy `json:"command_rules,omitempty"`

	// profile は、この会話のプロファイル(決まりを引くため。0014 の 6)。保存しない(会話の仕組みが読むたびに入れる。withProfile)。
	// nil ならプロファイルを持たない(決まり無し)
	profile *Profile
	// conv は、この設定の会話の ID(worktree の結び付けを引くため。0039)。保存しない(load が入れる)。
	// 画面から来た設定・新しい会話の画面の設定では空(まだ worktree が無いので、引かなくてよい)
	conv uuid.UUID
	// toolsStopped は、ツールを使いすぎたなどで、この送信の残りをツールなしで答えさせるか(agent.go)。保存しない。
	// ふだんは BuiltinOff と MCPServers を空にすれば足りるが、その回だけのツールの決まり(SetFixedTools)はそれを見ないので、印でも伝える
	toolsStopped bool
}

// ContextSize は確保する作業領域の大きさ(トークン数)。
// 会話の上限まで詰めたプロンプトのあとに、返事の上限まで書いても溢れない大きさにする。
func (s ConversationSettings) ContextSize() int {
	return s.HistoryTokens + s.ReplyTokens
}

// compact の方式(compact.go)
const (
	CompactNone     = "none"     // 何もしない。上限を超えたら生成する前に止める
	CompactTruncate = "truncate" // 古い発言から順に、モデルに渡すのをやめる
	CompactSummary  = "summary"  // 古い部分をモデル自身に要約させ、「要約 + 最近の発言」を渡す
)

// normalized は、この機能より前に保存された設定(compact が空)を、新しい会話の既定と同じ summary にする。
func (s ConversationSettings) normalized() ConversationSettings {
	switch s.Compact {
	case CompactNone, CompactTruncate, CompactSummary:
	default:
		s.Compact = CompactSummary
	}
	if s.MCPServers == nil {
		s.MCPServers = []string{} // 画面の型を「配列」だけにする(null にしない)
	}
	return s
}

// asDefaults は「新しい会話の既定の設定」にするときの形。ワークスペースは外す(会話ごとに毎回選ぶ)。
// 会話だけのツールの扱いの上書きも外す(その会話のためのものなので)。
// 使う MCP のサーバーと組み込みのツールを使うかも外す(新しい会話で最初から使うものは、設定の画面の「ツール」で決める。Conversations.Defaults)。
func (s ConversationSettings) asDefaults() ConversationSettings {
	s = s.normalized()
	s.Workspace, s.WorkDir, s.Worktree, s.WorktreeName = "", "", false, ""
	s.ToolPolicies = nil
	s.CommandRules = nil
	s.MCPServers = []string{}
	s.BuiltinOff = false
	return s
}

// validate は、保存する前に設定を確かめる。
func (s ConversationSettings) validate() error {
	// 作業フォルダは画面のダイアログで選ぶので、ふつうは絶対パス。相対パスだと、アプリを起動した場所で意味が変わってしまう
	if s.WorkDir != "" && !filepath.IsAbs(s.WorkDir) {
		return fmt.Errorf("作業フォルダは絶対パスで指定してください(%s)", s.WorkDir)
	}
	if err := checkWorktreeName(s.WorktreeName); err != nil {
		return err
	}
	if s.HistoryTokens < 0 || s.ReplyTokens < 0 {
		return fmt.Errorf("会話の上限と返事の上限は 1 以上にしてください(%d / %d)", s.HistoryTokens, s.ReplyTokens)
	}
	for name, p := range s.ToolPolicies {
		if !p.ValidInConversation() {
			return fmt.Errorf("ツール %s の扱い %q は知らない値です(on / off / ask / allow)", name, p)
		}
	}
	for rule, p := range s.CommandRules {
		if _, ok := tool.RuleHead(rule); !ok {
			return fmt.Errorf("コマンドの許可 %q は「go test *」の形ではありません", rule)
		}
		if p != config.ToolAllow && p != config.ToolOff {
			return fmt.Errorf("コマンド %q の扱い %q は知らない値です(allow / off)", rule, p)
		}
	}
	return nil
}

// StoredMessage は保存された発言1件。
//
// モデルに渡すのは Role・Content・Thinking・ToolCalls(format.Message)。思考をプロンプトに入れるかは書式が決める。
// Model・Stats・ToolResult は、画面で後から見返すために残している。
//
// 1回の送信でツールを使うと、発言は次のように並ぶ(どれも1件ずつ保存する):
//
//	user → assistant(ToolCalls あり)→ tool → tool → assistant(ToolCalls あり)→ tool → assistant(答え)
type StoredMessage struct {
	ID             uuid.UUID         `json:"id"` // UUIDv7。発言の順番はこの並びで決まる
	ConversationID uuid.UUID         `json:"conversation_id"`
	Role           string            `json:"role"`                  // system / user / assistant / tool
	Content        string            `json:"content"`               // 答え。答えが出なかった回は理由の文。tool はツールの結果の文
	Thinking       string            `json:"thinking"`              // 思考
	Model          string            `json:"model"`                 // どのモデルの返事か(assistant のみ)
	Stats          *ReplyStats       `json:"stats"`                 // 生成の記録(assistant のみ)
	ToolCalls      []format.ToolCall `json:"tool_calls,omitempty"`  // その回のツール呼び出し(assistant のみ)
	ToolResult     *ToolResult       `json:"tool_result,omitempty"` // どの呼び出しの結果か(tool のみ)
	// Excluded は、ユーザーが選んで「モデルに渡さない」にした発言(0011)。画面には薄く残し、モデルに渡す履歴からは外す(Conversations.forModel)
	Excluded bool `json:"excluded,omitempty"`
	// Elided は、今の組の中の compact(0040)で省略して渡すことにした発言(elide.go)。一歩(返事とその呼び出しの結果)の単位で付く。
	// tool は結果の代わりに短い札を、assistant は思考を空にして渡す(promptMessages)。DB の文と思考はそのまま(画面には全部残す)
	Elided bool `json:"elided,omitempty"`
	// Files は、発言に付けて読み込んだファイル(user のみ。0030)。保存は発言とは別の表。
	// モデルに渡すときに、テキストのファイルは発言の文の前に展開する(files.go の withFiles)
	Files []File `json:"files,omitempty"`
	// Check は、返事のあとにアプリが go build・go test を動かした確認の記録(0078。check.go)。確認の発言だけに付く(role は user)。
	// Content はモデルに渡す文(落ちたとき)か、コマンドの出力(通ったとき)。画面は吹き出しではなく確認のカードで出す。
	// 通った・確かめていない確認はモデルに渡さない(forModel)
	Check     *Check    `json:"check,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

// ToolResult はツールの結果1件の記録(結果の文そのものは StoredMessage.Content)。
type ToolResult struct {
	Call    format.ToolCall `json:"call"`              // どの呼び出しの結果か(書式に依存しない形。名前・引数)
	Error   bool            `json:"error"`             // エラーだったか(Content は「エラー: …」)
	Sec     float64         `json:"sec"`               // 実行にかかった秒数(確認を待った時間は入らない)
	Confirm *Confirmation   `json:"confirm,omitempty"` // 実行前の確認の結果。確認が要らないツール・確認する前に止まった呼び出しは nil
	Server  string          `json:"server,omitempty"`  // MCP のサーバーのツールなら、そのサーバーの名前(settings.json の名前)。組み込みのツールは空
	// Notice は、このツールを実行する前にアプリがしたことのお知らせ(画面のカードに出す。モデルには渡さない)。
	// worktree を作ったこと・本体のコミットしていない変更や Git に入っていないものは入らないこと(0039)
	Notice string `json:"notice,omitempty"`
	// AllowedBy は、確認するはずのツールを確認せずに実行した理由(画面のカードに1行出す。モデルには渡さない。0076)。
	// 「worktree の中なので確認しませんでした」「go test はこの会話で許しています」など。確認しなかった理由が無ければ空
	AllowedBy string `json:"allowed_by,omitempty"`
}

// Confirmation は、実行前の確認(書き換えるツール)へのユーザーの答え。再起動しても見えるよう、結果と一緒に保存する。
type Confirmation struct {
	Approved bool   `json:"approved"`         // 実行した。false なら拒否した
	Reason   string `json:"reason,omitempty"` // 拒否の理由(ユーザーが書いたもの。空でもよい)
	// Remember は、このツールのこれから先の扱い(会話の上書きに書く ToolPolicy の値)。空ならこの1回だけ。
	// 確認のカードの「この会話では今後聞かない」(allow)・「今後許可しない」(off)など(0010)。
	// 真偽値ではなく値で持つのは、操作を足すときに値を足すだけで済むようにするため
	Remember config.ToolPolicy `json:"remember,omitempty"`
	// ForReply は、Remember をこの返事(送信1回ぶんのツールのループ)の間だけにするか(確認のカードの「この返事の間」。0051 の決定事項 10〜12)。
	// true なら会話の設定には書かず、返事が終わったら忘れる(停止・エラーで止まったときも)。Remember は allow(聞かずに実行)か off(聞かずに断る)。
	// カードの記録から、どの範囲で答えたかが分かるように、答えと一緒に保存する
	ForReply bool `json:"for_reply,omitempty"`
	// Heads は、run_command で「今後も同じ」が効いたコマンドの頭(go test など。0076)。Remember はツールではなく、この頭に効いた。
	// 頭ごとに off にしたものを聞かずに断ったときも、どの頭に当たったかを入れる
	Heads []string `json:"heads,omitempty"`
}

// Compaction は要約1件(compact の summary)。
//
// 保存するのは「どの発言までを要約したか」と「要約の文」だけ。会話の上限に依存する値(どこから渡すか)は
// 保存せず、毎回その時点の上限とモデルで計算し直す。
type Compaction struct {
	ID             uuid.UUID     `json:"id"` // UUIDv7。最新の要約はこの並びで決まる
	ConversationID uuid.UUID     `json:"conversation_id"`
	UptoMessageID  uuid.UUID     `json:"upto_message_id"` // この発言(を含む)までを要約した
	Summary        string        `json:"summary"`         // 要約の文。前回までの要約も含んだ、積み重ねた結果
	Model          string        `json:"model"`           // 要約を作ったモデル
	Stats          *CompactStats `json:"stats"`           // 記録用。判断には使わない
	CreatedAt      time.Time     `json:"created_at"`
}

// CompactStats は要約1件の記録。画面の区切りを開いたときに見せる。
// トークン数は、そのときのモデルで数えた値(モデルが変わると変わるので、判断には使わない)。
type CompactStats struct {
	engine.GenerateStats         // 要約の生成の記録(要約を作るのに読ませたトークン数・生成したトークン数など)
	BeforeTokens         int     `json:"before_tokens"` // 要約する前の、モデルに渡す文字列のトークン数
	AfterTokens          int     `json:"after_tokens"`  // 要約したあとの、モデルに渡す文字列のトークン数
	Messages             int     `json:"messages"`      // 今回の要約に入れた発言の数
	Sec                  float64 `json:"sec"`           // 要約にかかった秒数
}

// ReplyStats は返事1件の記録。エンジンの GenerateStats に、会話の仕組みで測った値を足したもの。
// 再起動した後も、画面の統計行や「思考の過程(N秒)」を作り直せるように保存する。
type ReplyStats struct {
	engine.GenerateStats
	FirstSec float64 `json:"first_sec"` // 送信から最初の文字が出るまでの秒数
	ThinkSec float64 `json:"think_sec"` // 思考にかかった秒数
	NoAnswer bool    `json:"no_answer"` // 答えが出ないまま終わり、Content が理由の文になっている
}
