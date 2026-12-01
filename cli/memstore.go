package cli

// memstore.go: --no-save のときの保存先(決定事項 13・16)。
//
// 会話・発言・要約だけをこのプロセスのメモリに置き、ほかの保存の約束(プロファイル・決まり・設定)は aibow-server に頼む。
// aibow.Store を埋め込んで、会話のメソッドだけを上書きする形にしている。プロファイルを読めないと、配られたプロファイル・
// 管理者の決まりが効かなくなるため、丸ごとメモリにはしない。
// メモリの中の SQLite を使わないのは、会話の行がプロファイルの ID を外部キーで指していて、aibow-server のプロファイルの ID を入れられないため。

import (
	"context"
	"slices"
	"sync"
	"time"
	"uuid"

	"github.com/secondarykey/aibow"
)

// memConvs は、会話をメモリに置く保存先。会話以外は埋め込んだ Store(aibow-server)のまま。
type memConvs struct {
	aibow.Store

	mu          sync.Mutex
	convs       map[uuid.UUID]aibow.Conversation
	messages    []aibow.StoredMessage
	compactions []aibow.Compaction
}

func newMemConvs(base aibow.Store) *memConvs {
	return &memConvs{Store: base, convs: map[uuid.UUID]aibow.Conversation{}}
}

func (s *memConvs) ListConversations(context.Context) ([]aibow.Conversation, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []aibow.Conversation{}
	for _, c := range s.convs {
		out = append(out, c)
	}
	slices.SortFunc(out, func(a, b aibow.Conversation) int { return b.UpdatedAt.Compare(a.UpdatedAt) })
	return out, nil
}

func (s *memConvs) Conversation(_ context.Context, id uuid.UUID) (aibow.Conversation, []aibow.StoredMessage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.convs[id]
	if !ok {
		return aibow.Conversation{}, nil, aibow.ErrNotFound
	}
	var ms []aibow.StoredMessage
	for _, m := range s.messages {
		if m.ConversationID == id {
			ms = append(ms, m)
		}
	}
	slices.SortFunc(ms, func(a, b aibow.StoredMessage) int { return a.ID.Compare(b.ID) })
	return c, ms, nil
}

func (s *memConvs) ConversationOnly(_ context.Context, id uuid.UUID) (aibow.Conversation, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.convs[id]
	if !ok {
		return aibow.Conversation{}, aibow.ErrNotFound
	}
	return c, nil
}

func (s *memConvs) CreateConversation(_ context.Context, c aibow.Conversation) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.convs[c.ID] = c
	return nil
}

func (s *memConvs) UpdateConversation(_ context.Context, c aibow.Conversation) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	old, ok := s.convs[c.ID]
	if !ok {
		return aibow.ErrNotFound
	}
	old.Title, old.Settings, old.ProfileID, old.UpdatedAt = c.Title, c.Settings, c.ProfileID, c.UpdatedAt
	s.convs[c.ID] = old
	return nil
}

func (s *memConvs) TouchConversation(_ context.Context, id uuid.UUID, at time.Time, autoTitle string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.convs[id]
	if !ok {
		return aibow.ErrNotFound
	}
	c.UpdatedAt = at
	if c.Title == "" {
		c.Title = autoTitle
	}
	s.convs[id] = c
	return nil
}

func (s *memConvs) DeleteConversation(_ context.Context, id uuid.UUID) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.convs, id)
	s.messages = slices.DeleteFunc(s.messages, func(m aibow.StoredMessage) bool { return m.ConversationID == id })
	s.compactions = slices.DeleteFunc(s.compactions, func(c aibow.Compaction) bool { return c.ConversationID == id })
	return nil
}

func (s *memConvs) AddMessage(_ context.Context, m aibow.StoredMessage) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.convs[m.ConversationID]; !ok {
		return aibow.ErrNotFound
	}
	s.messages = append(s.messages, m)
	return nil
}

// setMessages は、ids の発言を change で書き換える。
func (s *memConvs) setMessages(ids []uuid.UUID, change func(*aibow.StoredMessage)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.messages {
		if slices.Contains(ids, s.messages[i].ID) {
			change(&s.messages[i])
		}
	}
}

func (s *memConvs) SetMessagesExcluded(_ context.Context, ids []uuid.UUID, excluded bool) error {
	s.setMessages(ids, func(m *aibow.StoredMessage) { m.Excluded = excluded })
	return nil
}

func (s *memConvs) SetMessagesElided(_ context.Context, ids []uuid.UUID) error {
	s.setMessages(ids, func(m *aibow.StoredMessage) { m.Elided = true })
	return nil
}

func (s *memConvs) DeleteMessages(_ context.Context, ids []uuid.UUID) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.messages = slices.DeleteFunc(s.messages, func(m aibow.StoredMessage) bool { return slices.Contains(ids, m.ID) })
	return nil
}

func (s *memConvs) DiscardFile(_ context.Context, id uuid.UUID) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, m := range s.messages {
		for j, f := range m.Files {
			if f.ID == id {
				files := slices.Clone(m.Files) // 呼んだ側に返した発言と同じ配列を書き換えない
				files[j].Data, files[j].Discarded = nil, true
				s.messages[i].Files = files
				return nil
			}
		}
	}
	return aibow.ErrNotFound
}

// SearchMessages は、その場限りの会話を探さない(aibow-cli は会話の一覧を見せないので使わない)。
func (s *memConvs) SearchMessages(context.Context, aibow.SearchQuery) ([]aibow.SearchHit, error) {
	return []aibow.SearchHit{}, nil
}

func (s *memConvs) AddCompaction(_ context.Context, c aibow.Compaction) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.convs[c.ConversationID]; !ok {
		return aibow.ErrNotFound
	}
	s.compactions = append(s.compactions, c)
	return nil
}

func (s *memConvs) Compactions(_ context.Context, conv uuid.UUID) ([]aibow.Compaction, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []aibow.Compaction{}
	for _, c := range s.compactions {
		if c.ConversationID == conv {
			out = append(out, c)
		}
	}
	slices.SortFunc(out, func(a, b aibow.Compaction) int { return a.ID.Compare(b.ID) })
	return out, nil
}

// 共有と一覧の印は、その場限りの会話には付けない(aibow-server に無い会話の ID を送らない)
func (s *memConvs) SetConversationShare(context.Context, uuid.UUID, string, []string, []string) error {
	return aibow.ErrNotFound
}

func (s *memConvs) SetConversationInactive(context.Context, uuid.UUID, bool) error {
	return aibow.ErrNotFound
}
