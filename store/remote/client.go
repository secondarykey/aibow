package remote

// client.go: aibow.Store の HTTP 版(画面のアプリが aibow-server につないだときの保存先)。
//
// メソッドは1つずつ、名前と引数をそのまま保存の口に送るだけ(会話の仕組みの判断はしない)。
// つなぎ方(つなぎ先・API キー・証明書・つながらないときのエラー)は、生成と同じ api/client の Client を使う。

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sync/atomic"
	"time"
	"uuid"

	"github.com/secondarykey/aibow"
	apiclient "github.com/secondarykey/aibow/api/client"
	"github.com/secondarykey/aibow/log"
)

// Client は aibow.Store と aibow.ConversationLocks の HTTP 版。
type Client struct {
	c *apiclient.Client
	// noConversationOnly は、つないだ aibow-server が ConversationOnly を知らなかった(古い版)か(0068)。
	// 一度断られたら、そのあとは聞かずに Conversation で読む(毎回断られる往復をしない)
	noConversationOnly atomic.Bool
}

var _ Backend = (*Client)(nil)

// New は、生成と同じつなぎ先(api/client)で保存も頼む Client を作る。ここではまだつながない。
func New(c *apiclient.Client) *Client { return &Client{c: c} }

// call は、保存の口のメソッド name を args で呼び、戻り値を outs に読む(outs は戻り値の順。error は除く)。
// サーバーが code で知らせたエラーは、手元と同じエラー(aibow.ErrNotFound など)にする。
func (c *Client) call(ctx context.Context, name string, args []any, outs ...any) error {
	if args == nil {
		args = []any{}
	}
	var raw []json.RawMessage
	if err := c.c.Post(ctx, "/_aibow/store/"+name, args, &raw); err != nil {
		var ae *apiclient.APIError
		if errors.As(err, &ae) {
			if known := errorOf(ae.Code); known != nil {
				return known
			}
		}
		return err
	}
	if len(raw) != len(outs) {
		return fmt.Errorf("aibow-server とアプリの版をそろえてください(版が違うようです。保存の呼び出し %s の返事が %d 個でした。期待 %d 個)", name, len(raw), len(outs))
	}
	for i, o := range outs {
		if err := json.Unmarshal(raw[i], o); err != nil {
			return fmt.Errorf("aibow-server とアプリの版をそろえてください(保存の呼び出し %s の返事が読めません: %w)", name, err)
		}
	}
	return nil
}

// ---- 会話 -------------------------------------------------------------------------------

func (c *Client) ListConversations(ctx context.Context) (out []aibow.Conversation, err error) {
	err = c.call(ctx, "ListConversations", nil, &out)
	return out, err
}

func (c *Client) Conversation(ctx context.Context, id uuid.UUID) (conv aibow.Conversation, ms []aibow.StoredMessage, err error) {
	err = c.call(ctx, "Conversation", []any{id}, &conv, &ms)
	return conv, ms, err
}

// ConversationOnly は会話の行だけを読む(0068)。
// この呼び出しを知らない古い aibow-server なら、今までどおり Conversation で読んで発言を捨てる(エラーにしない)。
// 版の番号では見分けない(どの版から入ったかを、アプリに書いておく決まりが無いため。断られたら戻す)
func (c *Client) ConversationOnly(ctx context.Context, id uuid.UUID) (aibow.Conversation, error) {
	if !c.noConversationOnly.Load() {
		var conv aibow.Conversation
		err := c.call(ctx, "ConversationOnly", []any{id}, &conv)
		if !unknownMethod(err) {
			return conv, err
		}
		c.noConversationOnly.Store(true)
		log.Infof("aibow-server が古い版なので、会話の名前や設定を読むときも発言ごと読みます(aibow-server を新しくすると軽くなります)")
	}
	conv, _, err := c.Conversation(ctx, id)
	return conv, err
}

// unknownMethod は、aibow-server が保存の呼び出しの名前を知らなかった(古い版。404 で code が無い)か。
// 会話が無いときの 404 は code(not_found など)が付くので、call が手元のエラー(aibow.ErrNotFound)に戻していて、ここには当たらない
func unknownMethod(err error) bool {
	var ae *apiclient.APIError
	return errors.As(err, &ae) && ae.Status == http.StatusNotFound && ae.Code == ""
}

func (c *Client) CreateConversation(ctx context.Context, conv aibow.Conversation) error {
	return c.call(ctx, "CreateConversation", []any{conv})
}

func (c *Client) UpdateConversation(ctx context.Context, conv aibow.Conversation) error {
	return c.call(ctx, "UpdateConversation", []any{conv})
}

func (c *Client) TouchConversation(ctx context.Context, id uuid.UUID, at time.Time, autoTitle string) error {
	return c.call(ctx, "TouchConversation", []any{id, at, autoTitle})
}

func (c *Client) DeleteConversation(ctx context.Context, id uuid.UUID) error {
	return c.call(ctx, "DeleteConversation", []any{id})
}

func (c *Client) AddMessage(ctx context.Context, m aibow.StoredMessage) error {
	return c.call(ctx, "AddMessage", []any{m})
}

func (c *Client) SetMessagesExcluded(ctx context.Context, ids []uuid.UUID, excluded bool) error {
	return c.call(ctx, "SetMessagesExcluded", []any{ids, excluded})
}

func (c *Client) SetMessagesElided(ctx context.Context, ids []uuid.UUID) error {
	return c.call(ctx, "SetMessagesElided", []any{ids})
}

func (c *Client) DeleteMessages(ctx context.Context, ids []uuid.UUID) error {
	return c.call(ctx, "DeleteMessages", []any{ids})
}

func (c *Client) DiscardFile(ctx context.Context, id uuid.UUID) error {
	return c.call(ctx, "DiscardFile", []any{id})
}

// SearchMessages は本文で探す(0072)。探すのは aibow-server の server.db で、当たった発言と抜き出しだけが届く。
// この呼び出しを知らない古い aibow-server なら aibow.ErrSearchUnsupported(画面はエラーにせず、結果の欄に知らせる。決定事項 10)。
// ConversationOnly と違って覚えない(aibow-server を新しくしたら、アプリを起動し直さなくても探せるように。探すのは打つのが止まったときだけで、往復は少ない)
func (c *Client) SearchMessages(ctx context.Context, q aibow.SearchQuery) (hits []aibow.SearchHit, err error) {
	err = c.call(ctx, "SearchMessages", []any{q}, &hits)
	if unknownMethod(err) {
		return nil, aibow.ErrSearchUnsupported
	}
	return hits, err
}

func (c *Client) AddCompaction(ctx context.Context, comp aibow.Compaction) error {
	return c.call(ctx, "AddCompaction", []any{comp})
}

func (c *Client) Compactions(ctx context.Context, conv uuid.UUID) (out []aibow.Compaction, err error) {
	err = c.call(ctx, "Compactions", []any{conv}, &out)
	return out, err
}

// ---- 会話の共有(0018 の 11-2) ---------------------------------------------------------------

func (c *Client) SetConversationShare(ctx context.Context, id uuid.UUID, share string, with, groups []string) error {
	return c.call(ctx, "SetConversationShare", []any{id, share, with, groups})
}

func (c *Client) SharedConversations(ctx context.Context) (out []aibow.ConversationRef, err error) {
	err = c.call(ctx, "SharedConversations", nil, &out)
	return out, err
}

func (c *Client) UserConversations(ctx context.Context, name string) (out []aibow.ConversationRef, err error) {
	err = c.call(ctx, "UserConversations", []any{name}, &out)
	return out, err
}

func (c *Client) ReadConversation(ctx context.Context, id uuid.UUID) (out aibow.SharedRead, err error) {
	err = c.call(ctx, "ReadConversation", []any{id}, &out)
	return out, err
}

func (c *Client) SetConversationInactive(ctx context.Context, id uuid.UUID, inactive bool) error {
	return c.call(ctx, "SetConversationInactive", []any{id, inactive})
}

func (c *Client) Directory(ctx context.Context) (out aibow.Directory, err error) {
	err = c.call(ctx, "Directory", nil, &out)
	return out, err
}

// ---- プロファイル -------------------------------------------------------------------------

func (c *Client) ListProfiles(ctx context.Context) (out []aibow.Profile, err error) {
	err = c.call(ctx, "ListProfiles", nil, &out)
	return out, err
}

func (c *Client) Profile(ctx context.Context, id uuid.UUID) (p aibow.Profile, err error) {
	err = c.call(ctx, "Profile", []any{id}, &p)
	return p, err
}

func (c *Client) CreateProfile(ctx context.Context, p aibow.Profile) error {
	return c.call(ctx, "CreateProfile", []any{p})
}

func (c *Client) UpdateProfile(ctx context.Context, p aibow.Profile) error {
	return c.call(ctx, "UpdateProfile", []any{p})
}

func (c *Client) DeleteProfile(ctx context.Context, id uuid.UUID) error {
	return c.call(ctx, "DeleteProfile", []any{id})
}

func (c *Client) ProfileUseCounts(ctx context.Context) (out map[uuid.UUID]int, err error) {
	err = c.call(ctx, "ProfileUseCounts", nil, &out)
	return out, err
}

func (c *Client) SetProfileShare(ctx context.Context, id uuid.UUID, share string, with, groups []string) error {
	return c.call(ctx, "SetProfileShare", []any{id, share, with, groups})
}

func (c *Client) CreateGroup(ctx context.Context, name string) (out aibow.Group, err error) {
	err = c.call(ctx, "CreateGroup", []any{name}, &out)
	return
}

func (c *Client) RenameGroup(ctx context.Context, id uuid.UUID, name string) error {
	return c.call(ctx, "RenameGroup", []any{id, name})
}

func (c *Client) DeleteGroup(ctx context.Context, id uuid.UUID) error {
	return c.call(ctx, "DeleteGroup", []any{id})
}

func (c *Client) SetGroupMember(ctx context.Context, id uuid.UUID, user string, member bool) error {
	return c.call(ctx, "SetGroupMember", []any{id, user, member})
}

func (c *Client) SetGroupLeader(ctx context.Context, id uuid.UUID, user string, leader bool) error {
	return c.call(ctx, "SetGroupLeader", []any{id, user, leader})
}

// ---- 設定 -------------------------------------------------------------------------------
//
// アプリ全体の設定は、サーバーではその人の設定として置かれる(handler.go の appAsUser)。

func (c *Client) AppSetting(ctx context.Context, key string) (v string, ok bool, err error) {
	err = c.call(ctx, "AppSetting", []any{key}, &v, &ok)
	return v, ok, err
}

func (c *Client) SetAppSetting(ctx context.Context, key, value string) error {
	return c.call(ctx, "SetAppSetting", []any{key, value})
}

func (c *Client) UserSetting(ctx context.Context, key string) (v string, ok bool, err error) {
	err = c.call(ctx, "UserSetting", []any{key}, &v, &ok)
	return v, ok, err
}

func (c *Client) SetUserSetting(ctx context.Context, key, value string) error {
	return c.call(ctx, "SetUserSetting", []any{key, value})
}

// ---- 生成中の印 ---------------------------------------------------------------------------

func (c *Client) LockConversation(ctx context.Context, id uuid.UUID, holder string, until time.Time) error {
	return c.call(ctx, "LockConversation", []any{id, holder, until})
}

func (c *Client) UnlockConversation(ctx context.Context, id uuid.UUID, holder string) error {
	return c.call(ctx, "UnlockConversation", []any{id, holder})
}
