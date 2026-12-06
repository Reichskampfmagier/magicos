package main

import (
	"slices"
	"strings"
	"unicode"

	"magicos/internal/theme"
)

// Поиск — в любой раскладке, как в launch: запрос ищется как есть и в
// переводе по положению клавиш ЙЦУКЕН ↔ QWERTY. Запись подходит, если
// каждое слово запроса есть в её тексте (в любом месте, без учёта
// регистра).

// matches — подходит ли текст t под варианты запроса (нет вариантов —
// подходит всё).
func matches(t string, variants [][]string) bool {
	if len(variants) == 0 {
		return true
	}
	low := strings.ToLower(t)
	for _, words := range variants {
		ok := true
		for _, w := range words {
			if !strings.Contains(low, w) {
				ok = false
				break
			}
		}
		if ok {
			return true
		}
	}
	return false
}

// queryVariants — слова запроса как есть и в другой раскладке, строчными;
// пустой запрос — ни одного варианта.
func queryVariants(q string) [][]string {
	q = strings.ToLower(strings.Join(strings.Fields(q), " "))
	if q == "" {
		return nil
	}
	qs := []string{q}
	for _, v := range []string{swapLayout(q, theme.LatinOf), swapLayout(q, theme.CyrillicOf)} {
		if v != "" && !slices.Contains(qs, v) {
			qs = append(qs, v)
		}
	}
	out := make([][]string, len(qs))
	for i, v := range qs {
		out[i] = strings.Fields(v)
	}
	return out
}

// swapLayout переводит запрос в другую раскладку таблицей to; если не
// поменялось ничего — "".
func swapLayout(q string, to func(rune) (rune, bool)) string {
	changed := false
	r := []rune(q)
	for i, c := range r {
		if t, ok := to(c); ok {
			r[i], changed = unicode.ToLower(t), true
		}
	}
	if !changed {
		return ""
	}
	return string(r)
}
