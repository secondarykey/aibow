//go:build ignore

// install.go: aibow の exe を全部ビルドして、インストール先へコピーするスクリプト。
//
//	go run _cmd/install.go               ビルドして、インストール先へ exe をコピーする
//	go run _cmd/install.go -lib          llama.cpp の DLL(lib)もコピーする(llama.cpp の版を上げたとき)
//	go run _cmd/install.go -build-only   ビルドだけ(_cmd/aibow/bin に作るまで。Taskfile.local.yml の deploy・install が使う)
//
// 画面のアプリ(aibow)・aibow-server・aibow-mcp・aibow-cli の4つを、画面から順に作って _cmd/aibow/bin に置く。
// 順番に意味がある:
//
//  1. 画面のパッケージ(node_modules)が無ければ npm install する
//  2. wails3 build … バインディングの生成 → 画面のビルド(web/dist/app)→ 画面のアプリの exe
//  3. aibow-server … 2 の画面(web/dist/app)を埋め込むので、必ず 2 の後に作る(先に作ると古い画面が入る)
//  4. aibow-mcp・aibow-cli(画面を埋め込まないので、順番は問わない)
//
// 3 と 4 は、リリース(.github/workflows/release.yml)と同じく C コンパイラなしで -trimpath -ldflags="-w -s" を付ける
// (コンソールのアプリなので -H windowsgui は付けない)。go build なので、名乗る版は version のまま(+dev は付かない)。
//
// ビルドの後、インストール先から起動している4つを終わらせて(起動中の exe は上書きできないため)、exe をコピーする。
// インストール先は、各自の _cmd/aibow/Taskfile.local.yml の DEPLOY_DEST(local:install と同じ場所)から読む。
// インストール先はその PC の事情なので、リポジトリには書かない(Taskfile.local.yml は Git に入れない個人用のファイル)。
// Taskfile.local.yml が無ければ(worktree など)、ビルドだけにする。止めるのはビルドが通ってから(失敗したときに使えないままにしないため)。
//
// バージョンの反映・コミットはしない。それは local:deploy が受け持つ。
// macOS でも wails3 build(.app ではなく実行ファイル)にする。.app が要るときは _cmd/aibow で wails3 package を使う。
//
// リポジトリのルートで実行する。要るのは Go・Node.js(npm)・wails3。
// _cmd/version.go と同じフォルダに置く、このファイルだけで動くプログラム。
// 2つとも package main なので、ツール(go vet・gopls)が main の重複を言わないよう、go:build ignore で普段のビルドから外している(go run に直接渡せば動く)。
// 標準ライブラリだけを使う。
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"
)

// パスはリポジトリのルートからの相対パス
const (
	appDir        = "_cmd/aibow"
	frontendDir   = "_cmd/aibow/frontend"
	binDir        = "_cmd/aibow/bin"
	webIndex      = "web/dist/app/index.html"
	localTaskfile = "_cmd/aibow/Taskfile.local.yml"
)

// tools は go build で作るコンソールのアプリ(パッケージと exe の名前)。画面を埋め込む aibow-server を先にする
var tools = []struct{ pkg, name string }{
	{"./_cmd/aibow-server", "aibow-server"},
	{"./_cmd/aibow-mcp", "aibow-mcp"},
	{"./_cmd/aibow-cli", "aibow-cli"},
}

func main() {
	withLib := flag.Bool("lib", false, "llama.cpp の DLL(Taskfile.local.yml の LIB_SRC)もインストール先へコピーする")
	buildOnly := flag.Bool("build-only", false, "ビルドだけにする(インストール先へコピーしない)")
	flag.Parse()
	if flag.NArg() > 0 {
		fail(fmt.Errorf("知らない引数です: %s(使えるのは -lib と -build-only)", strings.Join(flag.Args(), " ")))
	}
	if *withLib && *buildOnly {
		fail(errors.New("-lib と -build-only は一緒に使えません(-build-only はコピーしないため)"))
	}
	start := time.Now()
	if err := install(*buildOnly, *withLib); err != nil {
		fail(err)
	}
	fmt.Printf("install: できました(%.0f 秒)\n", time.Since(start).Seconds())
}

func install(buildOnly, withLib bool) error {
	if err := checkRoot(); err != nil {
		return err
	}
	// インストール先は、時間のかかるビルドの前に読んで確かめる(書き方の誤りで、ビルドの後に止まらないように)
	var dest *target
	if !buildOnly {
		t, err := readTarget(withLib)
		if err != nil {
			return err
		}
		dest = t
	}
	if err := checkTools(); err != nil {
		return err
	}
	if err := ensureDeps(); err != nil {
		return err
	}
	if err := buildApp(); err != nil {
		return err
	}
	exe, err := goExe()
	if err != nil {
		return err
	}
	outs := []string{filepath.Join(binDir, "aibow"+exe)}
	for _, t := range tools {
		out, err := buildTool(t.pkg, t.name+exe)
		if err != nil {
			return err
		}
		outs = append(outs, out)
	}
	report(outs)
	if dest == nil {
		return nil
	}
	return deploy(dest, outs, withLib)
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "install:", err)
	os.Exit(1)
}

// checkRoot は、リポジトリのルートで動いているかを確かめる(パスを全部ルートからの相対で書いているため)。
func checkRoot() error {
	for _, p := range []string{"go.mod", filepath.Join(appDir, "Taskfile.yml"), filepath.Join(frontendDir, "package.json")} {
		if _, err := os.Stat(p); err != nil {
			return fmt.Errorf("%s が見つかりません。リポジトリのルートで go run _cmd/install.go と打ってください", p)
		}
	}
	return nil
}

// checkTools は、途中で止まらないよう、要るコマンドが揃っているかを先に確かめる。
func checkTools() error {
	if _, err := exec.LookPath("npm"); err != nil {
		return errors.New("npm が見つかりません。Node.js(20.19 以上)を入れてください")
	}
	if _, err := exec.LookPath("wails3"); err != nil {
		return errors.New("wails3 が見つかりません。README の「使ってみる」にある go install で Wails の CLI を入れてください")
	}
	return nil
}

// ensureDeps は、画面のビルドに要る npm のパッケージが無ければ入れる。
// wails3 build も node_modules が無ければ npm install するが、何が起きているか見えるよう、ここで先に行う
// (worktree のジャンクションのように、node_modules があれば何もしない。パッケージを増減したときは frontend で手で npm install する)。
func ensureDeps() error {
	if _, err := os.Stat(filepath.Join(frontendDir, "node_modules")); err == nil {
		return nil
	}
	step("画面のパッケージを入れます(npm install)")
	cmd := exec.Command("npm", "install")
	cmd.Dir = frontendDir
	if err := run(cmd); err != nil {
		return fmt.Errorf("npm install に失敗しました: %w", err)
	}
	return nil
}

// buildApp は画面のアプリを作る。wails3 build が、バインディングの生成・画面のビルド(web/dist/app)・exe までを行う。
func buildApp() error {
	step("画面と画面のアプリをビルドします(wails3 build)")
	cmd := exec.Command("wails3", "build")
	cmd.Dir = appDir
	if err := run(cmd); err != nil {
		return fmt.Errorf("画面のアプリのビルドに失敗しました: %w", err)
	}
	// aibow-server は web/dist/app を埋め込む。無ければ「画面がビルドされていません」のページが入ってしまうので、ここで止める
	if _, err := os.Stat(webIndex); err != nil {
		return fmt.Errorf("画面のビルド結果 %s がありません(wails3 build が画面を作っていません): %w", webIndex, err)
	}
	return nil
}

// buildTool はコンソールのアプリを bin に作る。リリースと同じ付け方にする(release.yml の「Build aibow-server, aibow-mcp and aibow-cli」)。
func buildTool(pkg, file string) (string, error) {
	out := filepath.Join(binDir, file)
	step(fmt.Sprintf("%s をビルドします(go build)", strings.TrimPrefix(pkg, "./_cmd/")))
	cmd := exec.Command("go", "build", "-trimpath", "-buildvcs=false", "-ldflags=-w -s", "-o", out, pkg)
	// C コンパイラなしでビルドできる状態を保つ(AGENTS.md の技術方針)
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
	if err := run(cmd); err != nil {
		return "", fmt.Errorf("%s のビルドに失敗しました: %w", file, err)
	}
	return out, nil
}

// goExe は exe の拡張子(Windows なら .exe)。GOOS を変えてビルドしたときに合わせるため、go env に聞く。
func goExe() (string, error) {
	out, err := exec.Command("go", "env", "GOEXE").Output()
	if err != nil {
		return "", fmt.Errorf("go env GOEXE を読めません: %w", err)
	}
	return strings.TrimSpace(string(out)), nil
}

// report は、できた exe とその大きさを並べる。
func report(files []string) {
	step("できた exe")
	for _, f := range files {
		st, err := os.Stat(f)
		if err != nil {
			fmt.Printf("  %s(見つかりません: %v)\n", f, err)
			continue
		}
		fmt.Printf("  %s(%.1f MB)\n", filepath.ToSlash(f), float64(st.Size())/1024/1024)
	}
}

func step(msg string) {
	fmt.Println("install:", msg)
}

// run はコマンドを動かし、出力をそのまま見せて、終わるまで待つ。
func run(cmd *exec.Cmd) error {
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	fmt.Println("install: >", strings.Join(cmd.Args, " "))
	return cmd.Run()
}

// ---- インストール先へのコピー ----------------------------------------------------------------

// target はインストール先と、コピーする llama.cpp の DLL のフォルダ(-lib のときだけ)。
type target struct {
	dest string // インストール先(Taskfile.local.yml の DEPLOY_DEST)
	lib  string // llama.cpp の DLL のフォルダ(LIB_SRC)。-lib でなければ空
}

// readTarget は、Taskfile.local.yml からインストール先(と -lib なら DLL のフォルダ)を読む。
// ファイルが無ければ nil を返し、ビルドだけにする(worktree には Taskfile.local.yml が無いことが多い)。
// 相対パスは、Taskfile.local.yml のある _cmd/aibow から見る(Task がそのフォルダで動かすのと同じ)。
func readTarget(withLib bool) (*target, error) {
	data, err := os.ReadFile(localTaskfile)
	if errors.Is(err, fs.ErrNotExist) {
		if withLib {
			return nil, fmt.Errorf("-lib を付けましたが、インストール先が決まっていません。%s を作って DEPLOY_DEST と LIB_SRC を書いてください", localTaskfile)
		}
		step(fmt.Sprintf("%s が無いので、ビルドだけにします(インストール先はそのファイルの DEPLOY_DEST で決めます)", localTaskfile))
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("%s を読めません: %w", localTaskfile, err)
	}
	text := string(data)
	dest, err := taskVar(text, "DEPLOY_DEST")
	if err != nil {
		return nil, err
	}
	t := &target{dest: resolve(dest)}
	if withLib {
		lib, err := taskVar(text, "LIB_SRC")
		if err != nil {
			return nil, err
		}
		t.lib = resolve(lib)
		if st, err := os.Stat(t.lib); err != nil || !st.IsDir() {
			return nil, fmt.Errorf("llama.cpp の DLL のフォルダ %s がありません。%s の LIB_SRC を直してください", t.lib, localTaskfile)
		}
	}
	return t, nil
}

// taskVar は、Taskfile.local.yml の vars に書いた値を1つ読む。YAML を全部は読まない(外部のパッケージを使わないため)。
// 読めるのは次の2つの書き方だけ:
//
//	DEPLOY_DEST: '{{.DEPLOY_DEST | default "D:/Program Files/aibow"}}'   # default の中の値
//	DEPLOY_DEST: "D:/Program Files/aibow"                                # そのまま書いた値
func taskVar(text, name string) (string, error) {
	re := regexp.MustCompile(`(?m)^[ \t]+` + regexp.QuoteMeta(name) + `:[ \t]*(.*)$`)
	m := re.FindStringSubmatch(text)
	if m == nil {
		return "", fmt.Errorf("%s に %s がありません。vars に %s: \"<パス>\" を書いてください", localTaskfile, name, name)
	}
	v := unquote(strings.TrimSpace(m[1]))
	if d := regexp.MustCompile(`default\s+"([^"]*)"`).FindStringSubmatch(v); d != nil {
		v = d[1]
	}
	if v == "" || strings.Contains(v, "{{") {
		return "", fmt.Errorf("%s の %s を読めません(%s)。default \"<パス>\" の形か、パスをそのまま書いてください", localTaskfile, name, strings.TrimSpace(m[1]))
	}
	return v, nil
}

// unquote は、YAML の値を囲む ' か " を外し、後ろの行末コメント(# …)を捨てる。囲まれていなければ # の前までを値にする。
func unquote(v string) string {
	if v != "" && (v[0] == '\'' || v[0] == '"') {
		if end := strings.IndexByte(v[1:], v[0]); end >= 0 {
			return v[1 : end+1]
		}
	}
	if i := strings.Index(v, " #"); i >= 0 {
		v = v[:i]
	}
	return strings.TrimSpace(v)
}

// resolve は、Taskfile.local.yml に書いたパスを、ルートから使えるパスにする。
func resolve(p string) string {
	p = filepath.FromSlash(p)
	if !filepath.IsAbs(p) {
		p = filepath.Join(appDir, p)
	}
	return filepath.Clean(p)
}

// deploy は、インストール先から起動している exe を終わらせてから、bin の exe(と -lib なら DLL)をコピーする。
func deploy(t *target, files []string, withLib bool) error {
	if err := os.MkdirAll(t.dest, 0o755); err != nil {
		return fmt.Errorf("インストール先 %s を作れません: %w", t.dest, err)
	}
	if err := stopRunning(t.dest); err != nil {
		return err
	}
	step(fmt.Sprintf("インストール先 %s へコピーします", t.dest))
	for _, f := range files {
		if err := copyFile(f, filepath.Join(t.dest, filepath.Base(f))); err != nil {
			return err
		}
	}
	if withLib {
		step(fmt.Sprintf("llama.cpp の DLL をコピーします(%s → %s)", t.lib, filepath.Join(t.dest, "lib")))
		n, err := copyDir(t.lib, filepath.Join(t.dest, "lib"))
		if err != nil {
			return err
		}
		fmt.Printf("  変わったファイル: %d 個\n", n)
	}
	step(fmt.Sprintf("aibow %s を %s にインストールしました", readVersion(), t.dest))
	return nil
}

// stopRunning は、インストール先から起動している aibow・aibow-server・aibow-mcp・aibow-cli を終わらせる(Windows では起動中の exe を上書きできないため)。
// 名前だけで止めると、wails3 dev・go run・worktree で動かしているものまで止めてしまうので、exe の場所で絞る。
// Windows 以外は止めない(動いている exe でも、下の copyFile のように名前を付け替えれば置き換えられる)。
func stopRunning(dest string) error {
	if runtime.GOOS != "windows" {
		return nil
	}
	abs, err := filepath.Abs(dest)
	if err != nil {
		return fmt.Errorf("インストール先 %s の場所が分かりません: %w", dest, err)
	}
	// 止めた exe の名前を1行ずつ出す。Wait-Process で、終わって exe を放すまで待つ
	script := `$dest = $env:AIBOW_INSTALL_DEST.TrimEnd('\') + '\'; ` +
		`$p = @(Get-Process aibow, aibow-server, aibow-mcp, aibow-cli -ErrorAction SilentlyContinue | Where-Object { $_.Path -and $_.Path.StartsWith($dest, [StringComparison]::OrdinalIgnoreCase) }); ` +
		`$p | ForEach-Object { '  ' + $_.Name + '(PID ' + $_.Id + ')' }; ` +
		`$p | Stop-Process -Force; $p | Wait-Process -Timeout 15 -ErrorAction SilentlyContinue; exit 0`
	cmd := exec.Command("powershell", "-NoProfile", "-NonInteractive", "-Command", script)
	// パスは環境変数で渡す(空白や ' を含むパスでも、PowerShell の文の中で壊れないように)
	cmd.Env = append(os.Environ(), "AIBOW_INSTALL_DEST="+abs)
	out, err := cmd.Output()
	if err != nil {
		return fmt.Errorf("インストール先から起動している aibow を終わらせられません。手で終わらせてからやり直してください: %w", err)
	}
	if s := strings.TrimRight(string(out), "\r\n"); s != "" {
		step("インストール先から起動していたものを終わらせました")
		fmt.Println(s)
	}
	return nil
}

// copyFile は、一時ファイルに書いてから名前を付け替える(途中で失敗しても、壊れた exe を残さないため)。
// 更新した時刻も写す(copyDir が、変わったファイルかを時刻と大きさで見るため)。
func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return fmt.Errorf("%s を開けません: %w", src, err)
	}
	defer in.Close()
	st, err := in.Stat()
	if err != nil {
		return fmt.Errorf("%s を読めません: %w", src, err)
	}
	tmp, err := os.CreateTemp(filepath.Dir(dst), "."+filepath.Base(dst)+".*")
	if err != nil {
		return fmt.Errorf("%s に書き込めません(管理者の権限が要る場所かもしれません): %w", filepath.Dir(dst), err)
	}
	defer os.Remove(tmp.Name()) // 名前を付け替えた後は消すものが無く、何もしない
	if _, err := io.Copy(tmp, in); err != nil {
		tmp.Close()
		return fmt.Errorf("%s をコピーできません: %w", dst, err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("%s をコピーできません: %w", dst, err)
	}
	if err := os.Chmod(tmp.Name(), st.Mode().Perm()); err != nil {
		return fmt.Errorf("%s の権限を付けられません: %w", dst, err)
	}
	if err := os.Chtimes(tmp.Name(), st.ModTime(), st.ModTime()); err != nil {
		return fmt.Errorf("%s の時刻を付けられません: %w", dst, err)
	}
	if err := os.Rename(tmp.Name(), dst); err != nil {
		return fmt.Errorf("%s を置き換えられません(まだ起動しているなら、終わらせてからやり直してください): %w", dst, err)
	}
	return nil
}

// copyDir は、フォルダの中を丸ごとコピーする。大きさか更新した時刻が違うファイルだけを写す
// (llama.cpp の DLL は数百 MB あるため。Taskfile.local.yml の copy-lib が使う robocopy と同じ考え方)。写した数を返す。
func copyDir(src, dst string) (int, error) {
	n := 0
	err := filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		to := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(to, 0o755)
		}
		from, err := d.Info()
		if err != nil {
			return err
		}
		if cur, err := os.Stat(to); err == nil && cur.Size() == from.Size() && cur.ModTime().Equal(from.ModTime()) {
			return nil
		}
		if err := copyFile(p, to); err != nil {
			return err
		}
		n++
		return nil
	})
	if err != nil {
		return n, fmt.Errorf("llama.cpp の DLL をコピーできません: %w", err)
	}
	return n, nil
}

// readVersion は、できた exe の版(_cmd/aibow/version)。読めなくてもインストールは済んでいるので、空の代わりに ? を返す。
func readVersion() string {
	b, err := os.ReadFile(filepath.Join(appDir, "version"))
	if err != nil {
		return "?"
	}
	return strings.TrimSpace(string(b))
}
