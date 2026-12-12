package main

import (
	"os"
	"path/filepath"
	"slices"
)

// entry — строка списка: имя файла или папки и флаг «папка».
type entry struct {
	name string
	dir  bool
}

// readEntries — список папки: папки всегда первыми, файлы после; внутри
// групп — порядок по имени (os.ReadDir уже сортирует байтово), скрытые
// файлы включаются. Симлинк на папку считается папкой; битый симлинк —
// файлом. Папку не читается — ошибка.
func readEntries(dir string) ([]entry, error) {
	list, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	out := make([]entry, 0, len(list))
	for _, d := range list {
		e := entry{name: d.Name(), dir: d.IsDir()}
		if !e.dir && d.Type()&os.ModeSymlink != 0 {
			if st, err := os.Stat(filepath.Join(dir, e.name)); err == nil && st.IsDir() {
				e.dir = true
			}
		}
		out = append(out, e)
	}
	slices.SortStableFunc(out, func(a, b entry) int {
		if a.dir == b.dir {
			return 0 // порядок имён сохраняется
		}
		if a.dir {
			return -1
		}
		return 1
	})
	return out, nil
}
