package tool

import (
	"slices"
	"testing"
)

// 区切りと頭の取り出しの表(0076 の完了の条件 7)。cmd.exe と sh の両方で同じに区切れるものだけを区切り、
// 迷うものは ask(頭が許されていても聞く)になることを確かめる。
func TestSplitCommand(t *testing.T) {
	cases := []struct {
		line  string
		heads []string // 区切ったそれぞれの頭(区切れないなら nil)
		ask   bool     // いつも聞くか
	}{
		// 頭の取り出し(決定事項 3)
		{"go test ./...", []string{"go test"}, false},
		{"git status -s", []string{"git status"}, false},
		{"ls -la", []string{"ls"}, false},
		{"npm run build", []string{"npm run"}, false},
		{"go", []string{"go"}, false},
		{`C:\Go\bin\go.exe test ./...`, []string{`C:\Go\bin\go.exe test`}, false}, // パスは読み替えない(別の頭)
		{"  go   vet\t./...  \n", []string{"go vet"}, false},                      // 前後の空白・改行は外す

		// つないだコマンド(決定事項 4)
		{"go build ./... && go vet ./...", []string{"go build", "go vet"}, false},
		{"go test ./... || echo failed", []string{"go test", "echo failed"}, false},
		{"go test ./...; rm x", []string{"go test", "rm x"}, false},
		{"go test ./... | findstr FAIL", []string{"go test", "findstr FAIL"}, false},
		{"go test ./... & rm x", []string{"go test", "rm x"}, false},
		{"go build ./...\ngo test ./...", []string{"go build", "go test"}, false},
		{"go build ./...\r\ngo test ./...", []string{"go build", "go test"}, false},
		{"go test ./... && go test ./...", []string{"go test"}, false}, // 同じ頭は1つ

		// 引用符の中の区切りは区切らない
		{`git commit -m "fix && test"`, []string{"git commit"}, false},
		{`git log --grep "a;b|c"`, []string{"git log"}, false},
		{`git commit -m 'fix the bug'`, []string{"git commit"}, false}, // ' の中に記号が無ければ、どちらで読んでも区切りは同じ

		// いつも聞くもの
		{"go test ./... > out.txt", []string{"go test"}, true},
		{"go test ./... 2>&1", []string{"go test", "1"}, true},
		{"sort < in.txt", []string{"sort <"}, true},
		{"go test `cat pkgs`", []string{"go test"}, true},
		{"go test $(go list ./...)", []string{"go test"}, true},
		{"echo $HOME", []string{"echo $HOME"}, true},
		{`echo "$HOME"`, []string{`echo "$HOME"`}, true},       // sh は "…" の中でも展開する
		{"echo %PATH%", []string{"echo %PATH%"}, true},         // cmd.exe の変数
		{`echo "%PATH%"`, []string{`echo "%PATH%"`}, true},     // cmd.exe は "…" の中でも展開する
		{"echo !x!", []string{"echo !x!"}, true},               // 遅延展開
		{"echo a ^& rm x", []string{"echo a", "rm x"}, true},   // cmd.exe では & は文字、sh では区切り
		{`echo a \& rm x`, []string{`echo a`, "rm x"}, true},   // sh では & は文字、cmd.exe では区切り
		{`echo 'a & rm x'`, []string{`echo 'a & rm x'`}, true}, // cmd.exe では ' は引用符にならない(区切りの結果は sh で読んだもの)
		{`echo 'a > b'`, []string{`echo 'a > b'`}, true},       // cmd.exe ではリダイレクト
		{`echo "a \" && rm x"`, nil, true},                     // sh では \" は引用符を閉じない(cmd.exe の読み方では閉じていない)
		{"(cd sub && rm x)", []string{"(cd sub", "rm x)"}, true},
		{"go test &&", []string{"go test"}, true}, // 区切りの後ろが空
		{"&& go test", []string{"go test"}, true}, // 区切りの前が空
		{"go test ./... &", []string{"go test"}, true},
		{"go test ;; go vet", []string{"go test", "go vet"}, true},
		{"echo \"unclosed", nil, true}, // 引用符が閉じていない(区切れない)
		{"echo 'unclosed", nil, true},
		{"", nil, true},
		{`go test ./... \`, []string{`go test`}, true}, // 行の続き
	}
	for _, c := range cases {
		p := SplitCommand(c.line)
		if got := p.Heads(); !slices.Equal(got, c.heads) {
			t.Errorf("%q の頭 = %q、want %q", c.line, got, c.heads)
		}
		if (p.Ask != "") != c.ask {
			t.Errorf("%q: いつも聞くか = %v(%s)、want %v", c.line, p.Ask != "", p.Ask, c.ask)
		}
	}
}

func TestRuleMatches(t *testing.T) {
	cases := []struct {
		rule string
		line string
		want bool
	}{
		{"go test *", "go test ./...", true},
		{"go test *", "go test", true}, // * は「頭だけ」も含む
		{"go test *", "go testx", false},
		{"go test *", "go vet ./...", false},
		{"go test *", "GO TEST ./...", false}, // 大文字と小文字は区別する(決定事項 A)
		{"go test:*", "go test -run X", true}, // Claude Code の古い書き方
		{"git status *", "git status -s", true},
		{"git status *", "git push", false},
		{"ls *", "ls -la", true},
		{"npm run build *", "npm run build", true},
		{"npm run build *", "npm run test", false},
		{"go *", "go test ./...", true},
		{"go test", "go test", false}, // * で終わらない形は読まない
		{"*", "rm x", false},
	}
	for _, c := range cases {
		seg := SplitCommand(c.line).Segments[0]
		if got := RuleMatches(c.rule, seg); got != c.want {
			t.Errorf("RuleMatches(%q, %q) = %v、want %v", c.rule, c.line, got, c.want)
		}
	}
}

func TestNormalizeRule(t *testing.T) {
	for in, want := range map[string]string{"go test *": "go test *", "go test:*": "go test *", " go  test  * ": "go test *"} {
		got, err := NormalizeRule(in)
		if err != nil || got != want {
			t.Errorf("NormalizeRule(%q) = %q, %v、want %q", in, got, err, want)
		}
	}
	for _, in := range []string{"go test", "*", "", " *"} {
		if _, err := NormalizeRule(in); err == nil {
			t.Errorf("NormalizeRule(%q) がエラーになりません", in)
		}
	}
	if got := CommandRule(CommandHead([]string{"go", "test", "./..."})); got != "go test *" {
		t.Errorf("CommandRule = %q", got)
	}
}
