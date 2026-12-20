package main

import (
	"fmt"
	"slices"
	"time"
)

// sortEntries — сортировка списка: папки всегда первыми, файлы после;
// внутри групп — по key (name, size, mtime); asc — по возрастанию.
// Порядок внутри групп детерминирован (имя — тай-брейк).
func sortEntries(in []entry, key string, asc bool) []entry {
	out := make([]entry, len(in))
	copy(out, in)
	slices.SortStableFunc(out, func(a, b entry) int {
		if a.dir != b.dir {
			if a.dir {
				return -1
			}
			return 1
		}
		c := 0
		switch key {
		case "size":
			c = cmpInt64(a.size, b.size)
		case "mtime":
			c = a.mtime.Compare(b.mtime)
		case "btime":
			c = a.btime.Compare(b.btime)
		default: // name
			c = cmpString(a.name, b.name)
		}
		if !asc {
			c = -c
		}
		if c != 0 {
			return c
		}
		return cmpString(a.name, b.name) // тай-брейк по имени
	})
	return out
}

func cmpInt64(a, b int64) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

func cmpString(a, b string) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

// fmtDate — дата для колонки: моложе дня — относительная («3 h ago»,
// «2 d ago»), старше — день.месяц.год («12.12.2026»).
func fmtDate(t, now time.Time) string {
	if t.IsZero() {
		return "—"
	}
	d := now.Sub(t)
	switch {
	case d < 0: // из будущего (часы, архив) — просто дата
		return t.Format("02.01.2006")
	case d < time.Hour:
		return fmt.Sprintf("%d m ago", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%d h ago", int(d.Hours()))
	case d <= 48*time.Hour:
		return fmt.Sprintf("%d d ago", int(d.Hours()/24))
	default:
		return t.Format("02.01.2006")
	}
}

// fmtSize — размер для колонки, округлённый: до килобайта — байты
// («512»), дальше — K, M, G, T по 1024; меньше 10 — с одним знаком
// после точки («1.5K»), иначе целое («34M»).
func fmtSize(n int64) string {
	if n < 1024 {
		return fmt.Sprintf("%d", n)
	}
	v := float64(n)
	for _, u := range []string{"K", "M", "G", "T", "P"} {
		v /= 1024
		if v < 1024 || u == "P" {
			if v < 10 {
				return fmt.Sprintf("%.1f%s", v, u)
			}
			return fmt.Sprintf("%.0f%s", v, u)
		}
	}
	return ""
}
