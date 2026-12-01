package cli

// sessions.go: --continue で続ける「最後の会話」を覚えるファイル(cli-sessions.json。2026-12-01、ユーザーと決めた。決定事項 21)。
//
// Claude Code の --continue と同じく、起動したフォルダごとに、そこで aibow-cli が最後に残した会話を覚える。
// 覚えるのは aibow-cli で残した会話だけなので、アプリやブラウザで使った会話とは混ざらない(仕様で --continue をやらないとしていた理由)。
// 会話は aibow-server にあり、このファイルは「どの会話か」の印だけ。その PC のものなので、会話の DB には入れない(AGENTS.md の技術方針)。
// つなぎ先も一緒に覚え、違う aibow-server では使わない(その aibow-server には無い会話なので)。
//
// メモ帳などから続けて何回も呼ばれるので、書くときは隣に書いてから置き換える(途中で落ちても壊れたファイルを残さない)。
// 読めない・書けないときは止めずにログに残す(--continue は新しい会話で始める)。

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"
	"uuid"

	"github.com/secondarykey/aibow/config"
	"github.com/secondarykey/aibow/log"
)

func logWarn(err error) { log.Warn(err.Error()) }

type sessionsFile struct {
	Sessions []session `json:"sessions"`
}

// session は、フォルダ1つで最後に残した会話。
type session struct {
	Folder       string    `json:"folder"`       // 起動したフォルダ(絶対パス)
	Server       string    `json:"server"`       // つないだ aibow-server
	Conversation uuid.UUID `json:"conversation"` // 会話の ID
	UpdatedAt    time.Time `json:"updatedAt"`
}

// lastConversation は、フォルダ folder で、aibow-server server に最後に残した会話。無ければ ok=false。
func lastConversation(path, folder, server string) (uuid.UUID, bool) {
	f, err := readSessions(path)
	if err != nil {
		logWarn(err)
		return uuid.UUID{}, false
	}
	i := f.index(folder, server)
	if i < 0 {
		return uuid.UUID{}, false
	}
	return f.Sessions[i].Conversation, true
}

// rememberConversation は、フォルダ folder で最後に残した会話を id にする。
func rememberConversation(path, folder, server string, id uuid.UUID) {
	if path == "" {
		return
	}
	f, err := readSessions(path)
	if err != nil {
		logWarn(err)
		f = sessionsFile{} // 壊れたファイルは、今の1件だけで書き直す(読めないままでは --continue が使えないため)
	}
	s := session{Folder: folder, Server: server, Conversation: id, UpdatedAt: time.Now()}
	if i := f.index(folder, server); i >= 0 {
		f.Sessions[i] = s
	} else {
		f.Sessions = append(f.Sessions, s)
	}
	if err := writeSessions(path, f); err != nil {
		logWarn(err)
	}
}

func (f sessionsFile) index(folder, server string) int {
	return slices.IndexFunc(f.Sessions, func(s session) bool {
		return sameFolder(s.Folder, folder) && config.SameServerURL(s.Server, server)
	})
}

// sameFolder は、2つのフォルダが同じか(Windows では大文字小文字を区別しない)。
func sameFolder(a, b string) bool {
	a, b = filepath.Clean(a), filepath.Clean(b)
	if runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}

func readSessions(path string) (sessionsFile, error) {
	var f sessionsFile
	if path == "" {
		return f, nil
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return f, nil
	}
	if err == nil {
		err = json.Unmarshal(data, &f)
	}
	if err != nil {
		return sessionsFile{}, fmt.Errorf("最後の会話を覚えるファイル %s を読めません(--continue は新しい会話で始めます): %w", path, err)
	}
	return f, nil
}

func writeSessions(path string, f sessionsFile) error {
	data, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("最後の会話を覚えるファイルのフォルダを作れません: %w", err)
	}
	tmp := fmt.Sprintf("%s.%d.tmp", path, os.Getpid()) // 同時に動くほかの aibow-cli と同じ一時ファイルにしない
	if err := os.WriteFile(tmp, append(data, '\n'), 0o600); err != nil {
		return fmt.Errorf("最後の会話を覚えるファイル %s を書けません: %w", path, err)
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return fmt.Errorf("最後の会話を覚えるファイル %s を書けません: %w", path, err)
	}
	return nil
}
