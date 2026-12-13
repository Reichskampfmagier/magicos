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
// «2 d ago»), старше — абсолютная («2026-12-12 14:30»).
func fmtDate(t, now time.Time) string {
	if t.IsZero() {
		return "—"
	}
	d := now.Sub(t)
	switch {
	case d < time.Hour:
		return fmt.Sprintf("%d m ago", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%d h ago", int(d.Hours()))
	case d <= 48*time.Hour:
		return fmt.Sprintf("%d d ago", int(d.Hours()/24))
	default:
		return t.Format("2006-01-02 15:04")
	}
}
