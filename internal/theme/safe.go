package theme

import (
	"strings"
	"unicode/utf8"
)

// Safe — чужой текст (имя файла, имя процесса) для кадра: управляющие
// знаки (до пробела, DEL, C1) и битые байты UTF-8 — «?», как у ls. Иначе имя
// с \n разбило бы строку, \r нарисовал бы имя поверх другого, а
// ESC-последовательность в имени стала бы командой терминалу.
func Safe(s string) string {
	clean := true
	for i := 0; i < len(s); {
		r, n := utf8.DecodeRuneInString(s[i:])
		if unsafeRune(r, n) {
			clean = false
			break
		}
		i += n
	}
	if clean {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); {
		r, n := utf8.DecodeRuneInString(s[i:])
		if unsafeRune(r, n) {
			b.WriteByte('?')
		} else {
			b.WriteString(s[i : i+n])
		}
		i += n
	}
	return b.String()
}

// unsafeRune — знак, которому не место в кадре.
func unsafeRune(r rune, n int) bool {
	return (r == utf8.RuneError && n <= 1) || r < 0x20 || (r >= 0x7f && r < 0xa0)
}
