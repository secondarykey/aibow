package main

import (
	"io"
	"log/slog"
	"os"
	"path/filepath"

	"github.com/secondarykey/aibow/log"
)

// logPrefix はログファイルの名前の頭(aibow-cli_<日付>.log)。アプリ・aibow-mcp と同じフォルダに置くので、別の名前にする
const logPrefix = "aibow-cli"

const (
	logKeepDays     = 60
	logCompressDays = 2
)

// startLog はログの出口を組む(aibow/log の Init)。形は aibow-mcp にならう。
//
//   - ファイル:アプリと同じフォルダ(%APPDATA%\aibow\logs。AIBOW_LOG_DIR で変えられる)の aibow-cli_<日付>.log。レベルは Info
//     (ツールの実行・生成の統計を、あとから追えるように)
//   - 標準エラー出力:--verbose のときだけ(レベルも Debug にする)。ふだんは、呼んだ側が標準エラーを読むのはエラーの1行だけで済むようにする
//
// 標準出力には書かない(答え・JSON だけにする。決定事項 10)。
// メモ帳などから続けて何回も呼ばれ、同じ日のファイルに複数のプロセスが書くので、各行にプロセスの番号(pid)を付ける。
// ログが書けなくても止めない。
func startLog(verbose bool) io.Closer {
	dir := os.Getenv("AIBOW_LOG_DIR")
	if dir == "" {
		if d, err := os.UserConfigDir(); err == nil {
			dir = filepath.Join(d, "aibow", "logs")
		}
	}
	level := slog.LevelInfo
	if verbose {
		level = slog.LevelDebug
	}
	c, err := log.Init(log.Options{
		Dir:          dir,
		KeepDays:     logKeepDays,
		CompressDays: logCompressDays,
		Root:         level,
		Console:      verbose,
		Prefix:       logPrefix,
	})
	log.SetLogger(log.Logger().With("pid", os.Getpid()))
	if err != nil {
		log.Warn(err.Error())
	}
	return c
}
