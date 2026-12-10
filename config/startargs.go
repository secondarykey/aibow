package config

// startargs.go: 環境変数の代わりに書ける起動の引数(0073)。画面のアプリが使う。
//
// 引数は環境変数の名前に読み替えて持ち、Env が環境変数より先に見る。
// こうすると、設定を読む側(_cmd/aibow の loadConfig)は今までどおり Env.String("AIBOW_DB", …) と書くだけで、
// 引数 > 環境変数 > 既定 の順になる(0073 の決定事項 4。aibow-server と同じく引数が一番強い)。
//
// 標準の flag パッケージを使わないのは、誤りで止めず、読めた分を使ってまとめて返すため。
// 画面のアプリはコンソールが無いので、flag の「使い方を出して終える」では誰にも見えない(決定事項 5)。

import (
	"errors"
	"fmt"
	"os"
	"strings"
)

// StartArg は、起動の引数1つ。
type StartArg struct {
	Name string // 引数の名前(-- を除いたもの。lib・db など)
	Env  string // 対応する環境変数(AIBOW_LIB など)
	Mark bool   // 値を取らない印(--llama-log のように、書けば "1")
}

// StartArgs は、読んだ起動の引数(環境変数の名前 → 書いた値)。nil のままでも使える(引数が無いのと同じ)。
type StartArgs map[string]StartValue

// StartValue は、書いた引数の名前と値。誤りの文に、環境変数ではなく書いた引数の名前を出すために名前も持つ。
type StartValue struct {
	Flag  string // --db など
	Value string
}

// Get は key(環境変数の名前)の値と、どこで決めたか(--db か AIBOW_DB)。引数に無ければ環境変数を読む。
func (s StartArgs) Get(key string) (value, from string) {
	if v, ok := s[key]; ok {
		return v.Value, v.Flag
	}
	return os.Getenv(key), key
}

// Lookup は key の値(引数 > 環境変数。どちらも無ければ空)。
func (s StartArgs) Lookup(key string) string {
	v, _ := s.Get(key)
	return v
}

// ParseStartArgs は、起動の引数(exe の名前を除いたもの)を defs に照らして読む。
// --名前 値・--名前=値・-名前 値 を受け付ける。同じ引数を2回書けば、後のものが勝つ。
// 知らない引数・値の無い引数は誤りにして読み飛ばし、読めた分と一緒に返す(1回の起動で全部の誤りが分かるように)。
func ParseStartArgs(argv []string, defs []StartArg) (StartArgs, error) {
	byName := map[string]StartArg{}
	for _, d := range defs {
		byName[d.Name] = d
	}
	out := StartArgs{}
	var errs []error
	for i := 0; i < len(argv); i++ {
		arg := argv[i]
		if !strings.HasPrefix(arg, "-") || arg == "-" || arg == "--" {
			errs = append(errs, fmt.Errorf("起動の引数 %q は使えません(--名前 値 の形で書いてください)", arg))
			continue
		}
		name, value, hasValue := strings.Cut(strings.TrimLeft(arg, "-"), "=")
		flag := "--" + name
		d, ok := byName[name]
		if !ok {
			errs = append(errs, fmt.Errorf("起動の引数 %s は使えません(書き間違いでないか確かめてください)", flag))
			continue
		}
		switch {
		case d.Mark && !hasValue:
			value = "1"
		case !hasValue:
			if i+1 >= len(argv) || isStartFlag(argv[i+1]) {
				errs = append(errs, fmt.Errorf("起動の引数 %s に値がありません(%s <値> の形で書いてください)", flag, flag))
				continue
			}
			i++
			value = argv[i]
		}
		out[d.Env] = StartValue{Flag: flag, Value: value}
	}
	return out, errors.Join(errs...)
}

// isStartFlag は、arg が次の引数の名前か(値が無いまま次の引数が来たのを見分ける。- で始まる値は --名前=値 で書く)。
func isStartFlag(arg string) bool {
	return strings.HasPrefix(arg, "-") && len(arg) > 1
}
