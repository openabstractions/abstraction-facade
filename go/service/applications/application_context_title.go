package applications

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// NormalizeChatTitle applies the typed Messages chat title
// bound and the shared untrusted display normalization. A missing title is an
// empty claim; callers supply their own explicit unnamed display label.
func NormalizeChatTitle(value string) (string, bool) {
	if !utf8.ValidString(value) || len(value) > 800 || utf8.RuneCountInString(value) > 200 {
		return "", false
	}
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == '\u2028' || r == '\u2029' || r >= '\u202a' && r <= '\u202e' || r >= '\u2066' && r <= '\u2069' {
			return -1
		}
		return r
	}, value), true
}
