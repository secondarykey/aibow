package aibow

import (
	"fmt"
	"testing"

	"github.com/secondarykey/aibow/config"
	"github.com/secondarykey/aibow/format"
)

// 会話の行しか使わないところは、発言とファイルを読まない(保存先の Conversation を呼ばない。0068 の完了の条件 4)。
func TestConversationRowOnly(t *testing.T) {
	cs, st := newTestConversations(t, &fakeGen{content: "ok"})
	c := mustCreate(t, cs)
	send(t, cs, c, "発言のある会話にする")
	got, _, err := cs.Get(ctx, c.ID)
	if err != nil {
		t.Fatal(err)
	}

	st.fullReads.Store(0)
	if err := cs.Rename(ctx, c.ID, "名前"); err != nil {
		t.Fatal(err)
	}
	if err := cs.UpdateSettings(ctx, c.ID, got.Settings); err != nil {
		t.Fatal(err)
	}
	if err := cs.SetToolPolicy(ctx, c.ID, "write_file", config.ToolAllow); err != nil {
		t.Fatal(err)
	}
	if _, err := cs.Pending(ctx, c.ID); err != nil {
		t.Fatal(err)
	}
	only, err := cs.GetOnly(ctx, c.ID)
	if err != nil {
		t.Fatal(err)
	}
	if n := st.fullReads.Load(); n != 0 {
		t.Errorf("会話を発言ごと %d 回読んだ(want 0)", n)
	}

	// GetOnly の設定は、Get と同じく使うときの設定(プロファイルの決まりを当てたもの)
	full, _, _ := cs.Get(ctx, c.ID)
	if only.Title != "名前" || only.Settings.ToolPolicies["write_file"] != full.Settings.ToolPolicies["write_file"] || only.Settings.conv != c.ID {
		t.Errorf("GetOnly と Get が違う:\n only %+v\n full %+v", only, full)
	}
}

// ツールを呼ぶたびに設定を読み直すが、そのときも発言は読まない(ツールを何回呼んでも、発言ごと読む回数は増えない)。
func TestRunToolReadsRowOnly(t *testing.T) {
	count := func(calls int) int32 {
		g := &fakeGen{}
		for i := range calls {
			g.replies = append(g.replies, fakeReply{toolCalls: []format.ToolCall{calc(fmt.Sprintf("%d+1", i))}})
		}
		g.replies = append(g.replies, fakeReply{content: "おわり"})
		cs, st, c := newToolConversation(t, g)
		st.fullReads.Store(0)
		send(t, cs, c, "見て")
		return st.fullReads.Load()
	}
	if one, three := count(1), count(3); one != three {
		t.Errorf("ツールを1回呼んだとき %d 回・3回呼んだとき %d 回、会話を発言ごと読んだ(同じはず)", one, three)
	}
}
