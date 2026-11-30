// Package i18n は CLI と GUI のメッセージを key で管理する (英語のみ)。
package i18n

import "fmt"

// T はメッセージ key の文言を返す。args があれば fmt.Sprintf で埋め込む。
func T(key string, args ...any) string {
	s, ok := messages[key]
	if !ok {
		panic("i18n: unknown message key " + key)
	}
	if len(args) > 0 {
		return fmt.Sprintf(s, args...)
	}
	return s
}

// Errorf は翻訳済みのメッセージでエラーを作る。
func Errorf(key string, args ...any) error {
	return fmt.Errorf("%s", T(key, args...))
}
