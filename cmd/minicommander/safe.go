package main

import (
	"strings"
	"unicode/utf8"
)

// safe — текст для кадра: управляющие знаки (до пробела, DEL, C1) и
// битые байты UTF-8 — «?», как у ls. Иначе имя с \n разбило бы строку
// (клики мимо), \r нарисовал бы имя поверх другого, а ESC-последовательность
// в имени стала бы командой терминалу.
func safe(s string) string {
	clean := true
	for i := 0; i < len(s); {
		r, n := utf8.DecodeRuneInString(s[i:])
		if bad(r, n) {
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
		if bad(r, n) {
			b.WriteByte('?')
		} else {
			b.WriteString(s[i : i+n])
		}
		i += n
	}
	return b.String()
}

// bad — знак, которому не место в кадре.
func bad(r rune, n int) bool {
	return (r == utf8.RuneError && n <= 1) || r < 0x20 || (r >= 0x7f && r < 0xa0)
}

// safeRunes — то же для текста поля ввода (переименование, поиск).
func safeRunes(rs []rune) string { return safe(string(rs)) }
