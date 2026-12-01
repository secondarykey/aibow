// aibow-cli は、コマンドラインから非対話でエージェントを動かすプログラム(0071)。
//
//	aibow-cli -p <依頼の文> [--mcp-config <パス>] [--allowedTools <名前,…>] [--add-dir <パス>] …
//
// aibow-server につないで生成だけを頼み、エージェントループ・ツール・MCP のクライアントはこのプロセスの中で動かす。
// 答えを標準出力に書いて終わる。引数は `claude -p` にそろえている(呼ぶ側がコマンドを差し替えるだけで済むように)。
//
// 中身は cli パッケージにあり、ここは引数を読んでログを組み、cli.Run を呼ぶだけ(_cmd/aibow-mcp と mcp/server の関係と同じ)。
// llama.cpp は読み込まない(DLL も要らない)。
package main

import (
	"cmp"
	"context"
	"os"
	"os/signal"
	"path/filepath"

	apiclient "github.com/secondarykey/aibow/api/client"
	"github.com/secondarykey/aibow/cli"
	"github.com/secondarykey/aibow/config"
	"github.com/secondarykey/aibow/internal/appversion"
)

func main() {
	os.Exit(run())
}

func run() int {
	a, err := cli.Parse(os.Args[1:])
	if err != nil {
		os.Stderr.Write([]byte("aibow-cli: " + err.Error() + "\n"))
		return cli.ExitUsage
	}
	// 置き場所の強さの順は 引数 > 環境変数 > 既定(0073。ほかのアプリから呼ぶとき、環境変数は設定しにくいため)
	var env config.Env
	e := cli.Env{
		Stdin: os.Stdin, Stdout: os.Stdout, Stderr: os.Stderr, StdinTerminal: cli.IsTerminal(os.Stdin),
		StderrTerminal: cli.IsTerminal(os.Stderr),
		SettingsPath:   cmp.Or(a.SettingsPath, env.String("AIBOW_SETTINGS", configFile("settings.json"))),
		ConnPath:       cmp.Or(a.ConnPath, env.String("AIBOW_CONNECTION", configFile("connection.json"))),
		SessionsPath:   cmp.Or(a.SessionsPath, env.String("AIBOW_CLI_SESSIONS", configFile("cli-sessions.json"))),
		Version:        appversion.Version(),
	}
	if wd, err := os.Getwd(); err == nil {
		e.Cwd = wd
	}
	closer := startLog(a.Verbose, cmp.Or(a.LogDir, os.Getenv("AIBOW_LOG_DIR")))
	defer closer.Close()

	// aibow-server へのリクエストに、このプログラムのバージョンを付ける(0054。サーバーが古い・新しいを見分ける)
	apiclient.SetAppVersion(e.Version)
	// Ctrl+C で止めたら、そこまでの返事を保存して終わる(会話の仕組みが ctx の取り消しを見る)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	return cli.Run(ctx, a, e)
}

// configFile は、画面のアプリの設定ファイルの場所(Windows では %APPDATA%\aibow\<name>。_cmd/aibow の configFile と同じ)。
// aibow-cli は読むだけで書かない(つなぎ先を、アプリと同じに決めるため)。
func configFile(name string) string {
	dir, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "aibow", name)
}
