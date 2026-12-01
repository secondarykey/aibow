package config

// env.go: 環境変数(AIBOW_ で始まるもの)を読む。アプリ(_cmd/aibow)と aibow-server で同じ読み方にする。
// 画面のアプリは、起動の引数(Args。startargs.go)を環境変数より先に見る(0073)。
//
// 誤りは見つけたところで止めず、まとめて返す(Err)。書き間違いが3つあれば、1回の起動で3つとも分かるように。
// アプリのリリース版(wails3 build)はコンソールが無いので、ログに出しただけでは誰にも見えない。呼ぶ側が画面やエラーで知らせる。
// 値が無い(空)ときは既定の値を使い、誤りにしない。

import (
	"errors"
	"fmt"
	"strconv"
)

// Env は環境変数を読む係。ゼロ値のまま使える。
type Env struct {
	// Args は起動の引数(0073)。書いてあれば環境変数より先に使う。誤りの文には書いた引数の名前(--db など)を出す
	Args StartArgs
	errs []error
}

// get は key の値と、どこで決めたか(引数の名前か環境変数の名前)。
func (e *Env) get(key string) (string, string) {
	return e.Args.Get(key)
}

// Lookup は key の値(引数 > 環境変数。どちらも無ければ空)。既定の値が無い設定・形を呼ぶ側で確かめる設定に使う。
func (e *Env) Lookup(key string) string {
	return e.Args.Lookup(key)
}

// String は key の値(無ければ def)。
func (e *Env) String(key, def string) string {
	if v, _ := e.get(key); v != "" {
		return v
	}
	return def
}

// Int は key の値を整数で読む(無いか、整数でなければ def。整数でなければ誤りに足す)。
func (e *Env) Int(key string, def int) int {
	v, from := e.get(key)
	if v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		e.Add(fmt.Errorf("%s は整数で指定してください: %q", from, v))
		return def
	}
	return n
}

// Bool は key の値を真偽値で読む(1 / 0・true / false など。無いか、読めなければ def)。
func (e *Env) Bool(key string, def bool) bool {
	v, from := e.get(key)
	if v == "" {
		return def
	}
	b, err := strconv.ParseBool(v)
	if err != nil {
		e.Add(fmt.Errorf("%s は 1 か 0(true か false)で指定してください: %q", from, v))
		return def
	}
	return b
}

// Float は key の値を数値で読む(無いか、数値でなければ def)。
func (e *Env) Float(key string, def float64) float64 {
	v, from := e.get(key)
	if v == "" {
		return def
	}
	f, err := strconv.ParseFloat(v, 64)
	if err != nil {
		e.Add(fmt.Errorf("%s は数値で指定してください: %q", from, v))
		return def
	}
	return f
}

// Add は誤りを足す。読んだ値を呼ぶ側で確かめた誤り(1 以上でない・フォルダが無いなど)も、ここにまとめる。
func (e *Env) Add(err error) {
	e.errs = append(e.errs, err)
}

// Err は、ここまでの誤りをまとめたもの(無ければ nil)。
func (e *Env) Err() error {
	return errors.Join(e.errs...)
}
