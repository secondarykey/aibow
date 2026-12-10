package cli

// list.go: 一覧の引数(--list-profiles・--list-models。0075)。
// --profile・--model に書く ID を、アプリの画面を開かずに確かめられるようにする。
// ほかのアプリが読むときは --output-format json で JSON の配列にする(text は人が読む形)。

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"unicode/utf8"

	"github.com/secondarykey/aibow"
)

// listItems は、プロファイルかモデルの一覧を標準出力に書いて終わる。
func listItems(ctx context.Context, a Args, env Env, d deps) int {
	var rows [][]string
	var items any
	if a.ListProfiles {
		var err error
		if rows, items, err = profileRows(ctx, d.store); err != nil {
			return env.fail(err)
		}
	} else {
		var err error
		if rows, items, err = modelRows(d); err != nil {
			return env.fail(err)
		}
	}
	if a.OutputFormat == FormatText {
		writeTable(env.Stdout, rows)
		return ExitOK
	}
	b, err := json.MarshalIndent(items, "", "  ")
	if err != nil {
		return env.fail(err)
	}
	fmt.Fprintln(env.Stdout, string(b))
	return ExitOK
}

// listedProfile は、--list-profiles の JSON の1つ。
type listedProfile struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Distributed bool   `json:"distributed"` // 配布されたもの(管理者が配っているものも)
	Default     bool   `json:"default"`     // 新しい会話で最初に選ばれる(--profile を書かないときに使う)
}

// profileRows は、新しい会話で選べるプロファイル(--profile に書けるもの)。表の先頭は見出し。
func profileRows(ctx context.Context, st aibow.Store) ([][]string, []listedProfile, error) {
	list, err := selectableProfiles(ctx, st)
	if err != nil {
		return nil, nil, err
	}
	// 既定は利用者ごとの設定なので、会話の仕組みに聞く(保存したものが無ければゼロの ID が返り、どれにも印は付かない)
	def, err := aibow.NewConversations(st, nil, aibow.AppSettings{}).DefaultProfile(ctx)
	if err != nil {
		return nil, nil, err
	}
	rows := [][]string{{"ID", "種類", "既定", "名前"}}
	items := []listedProfile{}
	for _, p := range list {
		mark := ""
		if p.ID == def.ID {
			mark = "既定"
		}
		rows = append(rows, []string{p.ID.String(), profileKind(p), mark, p.Name})
		items = append(items, listedProfile{ID: p.ID.String(), Name: p.Name, Distributed: p.Share != aibow.ShareNone, Default: p.ID == def.ID})
	}
	return rows, items, nil
}

// listedModel は、--list-models の JSON の1つ。
type listedModel struct {
	ID     string  `json:"id"`
	Name   string  `json:"name"`
	SizeGB float64 `json:"size_gb"`
	Format string  `json:"format"` // 動かす書式の名前(対応していなければ空)
}

// modelRows は、aibow-server が返すモデルの一覧(--model に書けるもの)。表の先頭は見出し。
func modelRows(d deps) ([][]string, []listedModel, error) {
	if d.models == nil {
		return nil, nil, fmt.Errorf("モデルの一覧を読めません(aibow-server につないでいません)")
	}
	list, err := d.models()
	if err != nil {
		return nil, nil, fmt.Errorf("aibow-server のモデルの一覧を読めません: %w", err)
	}
	rows := [][]string{{"ID", "大きさ", "書式", "名前"}}
	items := []listedModel{}
	for _, m := range list {
		format := m.Format
		if format == "" {
			format = "未対応"
		}
		rows = append(rows, []string{m.ID, fmt.Sprintf("%.1f GB", m.SizeGB), format, m.Name})
		items = append(items, listedModel{ID: m.ID, Name: m.Name, SizeGB: m.SizeGB, Format: m.Format})
	}
	return rows, items, nil
}

// writeTable は、列をそろえて表を書く。
// 標準の text/tabwriter は文字の数で幅を測るので、日本語(端末で2文字分の幅)が混ざるとずれる。ここでは見た目の幅で埋める。
// いちばん後ろの列は埋めない(行の後ろに空白を残さない)。
func writeTable(w io.Writer, rows [][]string) {
	var widths []int
	for _, r := range rows {
		for i, c := range r {
			if i >= len(widths) {
				widths = append(widths, 0)
			}
			widths[i] = max(widths[i], displayWidth(c))
		}
	}
	for _, r := range rows {
		var b strings.Builder
		for i, c := range r {
			b.WriteString(c)
			if i < len(r)-1 {
				b.WriteString(strings.Repeat(" ", widths[i]-displayWidth(c)+2))
			}
		}
		fmt.Fprintln(w, b.String())
	}
}

// displayWidth は、端末での見た目の幅のおおよそ(CJK の文字・かな・全角の記号を2、ほかを1と数える)。
func displayWidth(s string) int {
	n := 0
	for _, r := range s {
		if r >= 0x1100 && (r <= 0x115F || r >= 0x2E80 && r <= 0xA4CF || r >= 0xAC00 && r <= 0xD7A3 || r >= 0xF900 && r <= 0xFAFF ||
			r >= 0xFE30 && r <= 0xFE4F || r >= 0xFF00 && r <= 0xFF60 || r >= 0xFFE0 && r <= 0xFFE6) {
			n += 2
		} else if r != utf8.RuneError {
			n++
		}
	}
	return n
}
