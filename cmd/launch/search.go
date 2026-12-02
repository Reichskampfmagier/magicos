package main

import (
	"cmp"
	"slices"
	"strings"
	"unicode"

	"magicos/internal/theme"
)

// Поиск — в любой раскладке: запрос ищется как есть и в переводе по
// положению клавиш ЙЦУКЕН ↔ QWERTY в обе стороны (таблица — общая, из
// theme): «ашкуащч» находит Firefox, «ntktuhfv» — «Телеграм».
//
// Совпадение нечёткое, по силе:
//   - имя начинается с запроса («fire» → Firefox);
//   - каждое слово запроса — начало какого-то слова имени, по порядку
//     («lib wri», «writer» → LibreOffice Writer; слова — и по большим
//     буквам внутри: Libre·Office);
//   - запрос — первые буквы слов подряд («low» → LibreOffice Writer);
//   - запрос — кусок имени («fox» → Firefox).
// Имя — то, что в списке; совпадение в других именах (Name на других
// языках, GenericName, Keywords) — слабее такого же в имени.

// Сила совпадения: больше — выше в результатах; 0 — не подходит.
const (
	scorePrefix   = 4
	scoreWords    = 3
	scoreInitials = 2
	scoreSub      = 1
	// scoreName — прибавка, если совпало имя из списка, а не другое.
	scoreName = 4
)

// search — номера приложений, подходящих под запрос q: сильнее совпадение —
// выше; при равном — чаще запускаемое (rank — частота запусков по id, nil —
// без неё), потом в порядке списка (по алфавиту). Пустой запрос — все по
// порядку списка: частота на него не влияет.
func search(apps []app, q string, rank func(id string) float64) []int {
	variants := queryVariants(q)
	if len(variants) == 0 {
		out := make([]int, len(apps))
		for i := range apps {
			out[i] = i
		}
		return out
	}
	type hit struct {
		i, score int
		freq     float64
	}
	var hits []hit
	for i, a := range apps {
		if s := appScore(a, variants); s > 0 {
			h := hit{i: i, score: s}
			if rank != nil {
				h.freq = rank(a.ID)
			}
			hits = append(hits, h)
		}
	}
	slices.SortStableFunc(hits, func(a, b hit) int {
		if a.score != b.score {
			return b.score - a.score
		}
		return cmp.Compare(b.freq, a.freq)
	})
	out := make([]int, len(hits))
	for i, h := range hits {
		out[i] = h.i
	}
	return out
}

// queryVariants — запрос как есть и в другой раскладке, строчными; без
// повторов. Пустой запрос — ни одного.
func queryVariants(q string) []string {
	q = strings.ToLower(strings.Join(strings.Fields(q), " "))
	if q == "" {
		return nil
	}
	out := []string{q}
	for _, v := range []string{swapLayout(q, theme.LatinOf), swapLayout(q, theme.CyrillicOf)} {
		if v != "" && !slices.Contains(out, v) {
			out = append(out, v)
		}
	}
	return out
}

// swapLayout переводит запрос в другую раскладку таблицей to; знаки,
// которых в таблице нет (цифры, пробел), остаются. Если не поменялось
// ничего — "".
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

// appScore — сила совпадения приложения с лучшим из вариантов запроса.
func appScore(a app, variants []string) int {
	best := 0
	for _, v := range variants {
		if s := textScore(a.Name, v); s > 0 {
			best = max(best, s+scoreName)
		}
		for _, t := range a.Search {
			best = max(best, textScore(t, v))
		}
	}
	return best
}

// textScore — сила совпадения текста t с запросом q (строчным).
func textScore(t, q string) int {
	low := strings.ToLower(t)
	switch {
	case strings.HasPrefix(low, q):
		return scorePrefix
	case wordsMatch(words(t), strings.Fields(q)):
		return scoreWords
	case !strings.Contains(q, " ") && strings.HasPrefix(initials(words(t)), q):
		return scoreInitials
	case strings.Contains(low, q):
		return scoreSub
	}
	return 0
}

// wordsMatch — каждое слово запроса — начало своего слова текста, по
// порядку.
func wordsMatch(ws, qs []string) bool {
	j := 0
	for _, w := range ws {
		if j < len(qs) && strings.HasPrefix(w, qs[j]) {
			j++
		}
	}
	return j == len(qs)
}

// words — слова текста строчными: через пробелы и знаки, и по большой
// букве после маленькой (LibreOffice → libre, office).
func words(t string) []string {
	var out []string
	var cur []rune
	flush := func() {
		if len(cur) > 0 {
			out = append(out, strings.ToLower(string(cur)))
			cur = cur[:0]
		}
	}
	var prev rune
	for _, c := range t {
		switch {
		case !unicode.IsLetter(c) && !unicode.IsDigit(c):
			flush()
		case unicode.IsUpper(c) && unicode.IsLower(prev):
			flush()
			cur = append(cur, c)
		default:
			cur = append(cur, c)
		}
		prev = c
	}
	flush()
	return out
}

// initials — первые буквы слов подряд.
func initials(ws []string) string {
	var b strings.Builder
	for _, w := range ws {
		r := []rune(w)
		b.WriteRune(r[0])
	}
	return b.String()
}
