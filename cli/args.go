// Package cli は aibow-cli の中身(0071)。画面を持たず、1回の依頼を受けて答えを標準出力に書いて終わる。
//
// 組み立ては、サーバーモードの画面のアプリ(_cmd/aibow)から画面を外したものと同じ形:
// 生成は aibow-server に頼み(api/client)、エージェントループ・ツール・MCP のクライアントはこのプロセスの中で動かす。
// 途中経過(aibow.ChatEvent)の出口を、画面の代わりに標準出力にしているだけで、会話の仕組みは画面のアプリと同じものを使う。
//
// 引数は `claude -p` にそろえる(メモ帳などの呼び出しを、コマンドの名前を差し替えるだけで済ませるため。決定事項 2)。
// _cmd/aibow-cli は、引数を読んでログを組み、Run を呼ぶだけ。
package cli

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"uuid"
)

// 終了コード(決定事項 11)。
const (
	ExitOK    = 0 // 答えを書けた
	ExitError = 1 // 生成・ツール・つなぎ先のエラー(理由を標準エラーに1行)
	ExitUsage = 2 // 引数の誤り
)

// 出力の形(--output-format。決定事項 10)。
const (
	FormatText   = "text"
	FormatJSON   = "json"
	FormatStream = "stream-json"
)

// Args は aibow-cli の引数。
type Args struct {
	// Prompt は依頼の文。PromptStdin なら標準入力から読む(-p だけ・-p -・文が無いとき)
	Prompt      string
	PromptStdin bool

	Server      string // --server(つなぎ先)
	KeyFile     string // --key-file(1行目が API キー)
	Fingerprint string // --fingerprint(自己署名の証明書の SHA-256)

	// 環境変数の代わりに書ける置き場所(0073)。空なら環境変数 → 既定(_cmd/aibow-cli の main が決める)
	LogDir       string // --log-dir(AIBOW_LOG_DIR)
	SettingsPath string // --settings(AIBOW_SETTINGS)
	ConnPath     string // --connection(AIBOW_CONNECTION)
	SessionsPath string // --sessions(AIBOW_CLI_SESSIONS)

	MCPConfigs []string // --mcp-config(複数回書ける)
	// AllowedTools は --allowedTools に書いた名前(, と空白で分けたもの)。AllowedSet は1回でも書いたか(空でも書けば「何も許さない」)
	AllowedTools []string
	AllowedSet   bool
	AddDirs      []string // --add-dir(複数回書ける。最初のものがメイン)

	OutputFormat string // text / json / stream-json

	Model              string // --model
	Profile            string // --profile
	SystemPrompt       string // --system-prompt
	SystemSet          bool   // --system-prompt を書いたか(空の文でシステムプロンプトを外すこともできるように)
	AppendSystemPrompt string // --append-system-prompt

	NoThinking bool
	Verbose    bool
	Version    bool
	Help       bool
	NoSave     bool
	// ListProfiles・ListModels は、送らずにプロファイル・モデルの一覧を出して終わる(--list-profiles・--list-models。0075)
	ListProfiles bool
	ListModels   bool
	// NoArgs は引数が1つも無かったか(端末から起動したら、使い方を出して終える。prompt.go)
	NoArgs bool
	// Resume は --resume で続ける会話の ID(書かなければゼロ)
	Resume uuid.UUID
	// Continue は --continue(-c)。今いるフォルダで最後に残した会話を続ける(無ければ新しい会話。sessions.go)
	Continue bool
}

// UsageError は引数の誤り(終了コード 2)。
type UsageError struct{ msg string }

func (e *UsageError) Error() string { return e.msg }

func usagef(format string, args ...any) error {
	return &UsageError{msg: fmt.Sprintf(format, args...)}
}

// IsUsage は err が引数の誤りか。
func IsUsage(err error) bool {
	var u *UsageError
	return errors.As(err, &u)
}

// 値を取る引数。--名前=値 と --名前 値 の両方を受け付ける
var valueFlags = map[string]bool{
	"--server": true, "--key-file": true, "--fingerprint": true,
	"--log-dir": true, "--settings": true, "--connection": true, "--sessions": true,
	"--mcp-config": true, "--allowedTools": true, "--allowed-tools": true, "--add-dir": true,
	"--output-format": true, "--model": true, "--profile": true,
	"--system-prompt": true, "--append-system-prompt": true, "--resume": true, "-r": true,
}

// Parse は引数(exe の名前を除いたもの)を読む。誤りは UsageError。
//
// 標準の flag パッケージを使わないのは、`claude -p <文> --mcp-config …` のように、文のあとにも引数が続く形を読むため
// (flag は名前の無い引数が来たところで読むのをやめる)。また、-p の後ろの文は省けて、そのときは標準入力から読む。
func Parse(argv []string) (Args, error) {
	a := Args{OutputFormat: FormatText, NoArgs: len(argv) == 0}
	var positional []string
	for i := 0; i < len(argv); i++ {
		arg := argv[i]
		if arg == "--" {
			positional = append(positional, argv[i+1:]...)
			break
		}
		if !isFlag(arg) {
			positional = append(positional, arg)
			continue
		}
		name, value, hasValue := strings.Cut(arg, "=")
		switch name {
		case "-p", "--print":
			// -p の直後が引数でなければ、それが依頼の文(- なら標準入力)
			if hasValue {
				positional = append(positional, value)
			} else if i+1 < len(argv) && !isFlag(argv[i+1]) {
				positional = append(positional, argv[i+1])
				i++
			}
			continue
		case "--strict-mcp-config":
			continue // いつも効いている(決定事項 7)。差し替えやすくするために受け取るだけ
		case "--no-thinking":
			a.NoThinking = true
			continue
		case "--verbose":
			a.Verbose = true
			continue
		case "--version", "-v":
			a.Version = true
			continue
		case "--no-save":
			a.NoSave = true
			continue
		case "--list-profiles":
			a.ListProfiles = true
			continue
		case "--list-models":
			a.ListModels = true
			continue
		case "--continue", "-c":
			a.Continue = true
			continue
		case "-h", "--help":
			a.Help = true
			continue
		}
		if !valueFlags[name] {
			return a, usagef("知らない引数です: %s(aibow-cli -h で使える引数を出します)", name)
		}
		if !hasValue {
			if i+1 >= len(argv) {
				return a, usagef("%s の値がありません", name)
			}
			i++
			value = argv[i]
		}
		if err := a.set(name, value); err != nil {
			return a, err
		}
	}
	if err := a.setPrompt(positional); err != nil {
		return a, err
	}
	return a, a.check()
}

// isFlag は arg が引数の名前か(- だけは標準入力の印なので名前ではない)。
func isFlag(arg string) bool {
	return len(arg) > 1 && arg[0] == '-'
}

func (a *Args) set(name, value string) error {
	switch name {
	case "--server":
		a.Server = value
	case "--key-file":
		a.KeyFile = value
	case "--fingerprint":
		a.Fingerprint = value
	case "--log-dir":
		a.LogDir = value
	case "--settings":
		a.SettingsPath = value
	case "--connection":
		a.ConnPath = value
	case "--sessions":
		a.SessionsPath = value
	case "--mcp-config":
		a.MCPConfigs = append(a.MCPConfigs, value)
	case "--allowedTools", "--allowed-tools":
		a.AllowedSet = true
		a.AllowedTools = append(a.AllowedTools, splitNames(value)...)
	case "--add-dir":
		a.AddDirs = append(a.AddDirs, value)
	case "--output-format":
		a.OutputFormat = value
	case "--model":
		a.Model = value
	case "--profile":
		a.Profile = value
	case "--system-prompt":
		a.SystemPrompt, a.SystemSet = value, true
	case "--append-system-prompt":
		a.AppendSystemPrompt = value
	case "--resume", "-r":
		id, err := uuid.Parse(strings.TrimSpace(value))
		if err != nil {
			return usagef("--resume の会話の ID が読めません: %q", value)
		}
		a.Resume = id
	}
	return nil
}

// splitNames は --allowedTools の値を、, と空白で分ける(claude と同じく、どちらで区切ってもよい)。
//
// かっこの中(Bash(go test *) のコマンドの頭。0076)は分けない。
func splitNames(v string) []string {
	depth := 0
	return strings.FieldsFunc(v, func(r rune) bool {
		switch r {
		case '(':
			depth++
		case ')':
			depth = max(0, depth-1)
		}
		return depth == 0 && (r == ',' || r == ' ' || r == '\t' || r == '\n')
	})
}

// setPrompt は名前の無い引数から依頼の文を決める。無いか - なら標準入力から読む。
func (a *Args) setPrompt(positional []string) error {
	switch len(positional) {
	case 0:
		a.PromptStdin = true
	case 1:
		if positional[0] == "-" {
			a.PromptStdin = true
		} else {
			a.Prompt = positional[0]
		}
	default:
		return usagef("依頼の文は1つだけ渡してください(%d 個あります。空白を含む文は \" で囲みます)", len(positional))
	}
	return nil
}

func (a *Args) check() error {
	if !slices.Contains([]string{FormatText, FormatJSON, FormatStream}, a.OutputFormat) {
		return usagef("--output-format は text・json・stream-json のどれかにしてください: %q", a.OutputFormat)
	}
	if a.NoSave && a.Resume != (uuid.UUID{}) {
		return usagef("--resume と --no-save は一緒に使えません(続けた分を残さないと、次に続けたときに抜けるため)")
	}
	if a.NoSave && a.Continue {
		return usagef("--continue と --no-save は一緒に使えません(続けた分を残さないと、次に続けたときに抜けるため)")
	}
	if a.ListProfiles && a.ListModels {
		return usagef("--list-profiles と --list-models は一緒に使えません(1回に1つの一覧を出します)")
	}
	if a.Continue && a.Resume != (uuid.UUID{}) {
		return usagef("--continue と --resume は一緒に使えません(続ける会話はどちらか1つで決めてください)")
	}
	return nil
}

// Usage は -h で出す使い方。
const Usage = `使い方: aibow-cli -p <依頼の文> [引数]

aibow-server につないで、エージェントに1回の依頼をさせ、答えを標準出力に書いて終わります。
依頼の文を省くか - にすると、標準入力から読みます。

  --server <URL>               つなぐ aibow-server(無ければ、アプリと同じつなぎ先か http://127.0.0.1:8089)
  --key-file <パス>            API キーを書いたファイル(1行目。環境変数 AIBOW_API_KEY でも渡せます)
  --fingerprint <SHA-256>      自己署名の証明書のフィンガープリント
  --mcp-config <パス>          使う MCP のサーバー({"mcpServers": {...}}。何回も書けます)
  --allowedTools <名前,…>      確認せずに使うツール(書いたものだけを使います)
  --add-dir <パス>             ファイルのツールで扱うフォルダ(何回も書けます。最初のものがメイン)
  --output-format <形>         text(既定)・json・stream-json
  --model <名前>               使うモデル
  --profile <名前か ID>        使うプロファイル
  --system-prompt <文>         システムプロンプトを置き換える
  --append-system-prompt <文>  システムプロンプトの後ろに足す
  --no-thinking                思考させない
  --no-save                    会話を aibow-server に残さない
  --resume <会話の ID>         残した会話を続ける
  -c, --continue               このフォルダで最後に残した会話を続ける(無ければ新しい会話)
  --list-profiles              使えるプロファイルの ID と名前を出す(依頼の文は要りません)
  --list-models                使えるモデルの ID と名前を出す(依頼の文は要りません)
  --verbose                    ログを詳しくして、標準エラーにも出す
  --log-dir <フォルダ>         ログを書くフォルダ(AIBOW_LOG_DIR と同じ)
  --settings <パス>            読む settings.json(AIBOW_SETTINGS と同じ)
  --connection <パス>          読む connection.json(AIBOW_CONNECTION と同じ)
  --sessions <パス>            --continue で続ける会話の記録(AIBOW_CLI_SESSIONS と同じ)
  --version                    バージョンを出す
`
