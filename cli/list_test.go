package cli

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/secondarykey/aibow"
	"github.com/secondarykey/aibow/format"
	"github.com/secondarykey/aibow/models"
)

// --profile は名前か ID で選ぶ。自分のものと配られたものが同じ名前なら、ID を挙げて止める(0075 の完了の条件 1・2)。
// --list-profiles は選べるものを出す(完了の条件 3)
func TestProfileByID(t *testing.T) {
	h := newHarness(t, format.Output{Content: "はい"})
	// 1回送ると、alice の「既定」ができる
	if code, _, errs := h.run(t, "-p", "x"); code != ExitOK {
		t.Fatalf("%d %q", code, errs)
	}
	// 管理者 root が全員に「既定」を配る(alice の「既定」と同じ名前)
	root := addUser(t, h.st, "root")
	uid, _ := aibow.UserOf(root)
	if err := h.st.SetAdmin(root, uid, true, time.Now()); err != nil {
		t.Fatal(err)
	}
	app, _, _ := aibow.LoadAppSettings(root, h.st, initialApp)
	rcs := aibow.NewConversations(h.st, h.gen, app)
	if _, err := rcs.PrepareProfiles(root); err != nil {
		t.Fatal(err)
	}
	shared, err := rcs.ShareNew(root, aibow.DefaultProfileName, "", aibow.ShareAll, nil, nil)
	if err != nil {
		t.Fatal(err)
	}

	code, _, errs := h.run(t, "-p", "x", "--profile", aibow.DefaultProfileName)
	if code != ExitError || !strings.Contains(errs, "2 つあります") || !strings.Contains(errs, "配布: "+shared.ID.String()) {
		t.Errorf("同じ名前: %d %q", code, errs)
	}
	if code, _, errs := h.run(t, "-p", "x", "--profile", shared.ID.String(), "--no-save"); code != ExitOK {
		t.Errorf("ID で選ぶ: %d %q", code, errs)
	}
	if code, _, errs := h.run(t, "-p", "x", "--profile", "0193aaaa-0000-7000-8000-000000000000"); code != ExitError || !strings.Contains(errs, "ありません") {
		t.Errorf("無い ID: %d %q", code, errs)
	}

	// 一覧:text は見出しと2行、json は配列
	code, out, errs := h.run(t, "--list-profiles")
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if code != ExitOK || len(lines) != 3 || !strings.HasPrefix(lines[0], "ID") || !strings.Contains(out, shared.ID.String()) {
		t.Errorf("--list-profiles: %d %q %q", code, out, errs)
	}
	_, out, _ = h.run(t, "--list-profiles", "--output-format", "json")
	var list []listedProfile
	if err := json.Unmarshal([]byte(out), &list); err != nil || len(list) != 2 || list[0].Distributed || !list[0].Default || !list[1].Distributed {
		t.Errorf("json: %v %q", err, out)
	}
	if n := len(h.gen.prompts); n != 2 {
		t.Errorf("一覧で生成を頼んでいる: %d 回", n)
	}
}

// --list-models は aibow-server の一覧を出す。--list-profiles と一緒は引数の誤り
func TestListModels(t *testing.T) {
	h := newHarness(t)
	h.models = func() ([]models.Entry, error) {
		return []models.Entry{{ID: "ollama:qwen3.5:9b", Name: "qwen3.5:9b", SizeGB: 6.1, Format: "Qwen3.5"}, {ID: "file:x.gguf", Name: "x"}}, nil
	}
	code, out, _ := h.run(t, "--list-models")
	want := "ID                 大きさ  書式     名前\n" +
		"ollama:qwen3.5:9b  6.1 GB  Qwen3.5  qwen3.5:9b\n" +
		"file:x.gguf        0.0 GB  未対応   x\n"
	if code != ExitOK || out != want {
		t.Errorf("%d\n%s", code, out)
	}
	if code, _, _ := h.run(t, "--list-models", "--list-profiles"); code != ExitUsage {
		t.Errorf("一緒に書く: %d", code)
	}
}
