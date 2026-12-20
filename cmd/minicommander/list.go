package main

import (
	"os"
	"path/filepath"
	"slices"
	"time"

	"golang.org/x/sys/unix"
)

// entry — строка списка: имя файла или папки, флаг «папка», stat-поля
// (размер, время изменения). size папки = -1 (прочерк): папки не обходим
// ради цифры.
type entry struct {
	name  string
	dir   bool
	size  int64
	mtime time.Time
	btime time.Time // создан; нуль — файловая система не знает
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
		e := entry{name: d.Name(), dir: d.IsDir(), size: -1}
		if !e.dir && d.Type()&os.ModeSymlink != 0 {
			if st, err := os.Stat(filepath.Join(dir, e.name)); err == nil && st.IsDir() {
				e.dir = true
				e.size = -1
			}
		}
		_ = statEntry(filepath.Join(dir, e.name), &e) // дата — и у папок; ошибка stat не роняет строку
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

// statEntry — размер и время изменения файла (AT_SYMLINK_NOFOLLOW: у
// симлинка — его собственные метаданные, не цели). Путь должен существовать.
// Папке размер не ставится (e.dir → size остаётся -1): папки не обходим.
func statEntry(path string, e *entry) error {
	var st unix.Statx_t
	mask := unix.STATX_MTIME | unix.STATX_BTIME
	if !e.dir {
		mask |= unix.STATX_SIZE
	}
	if err := unix.Statx(unix.AT_FDCWD, path, unix.AT_SYMLINK_NOFOLLOW, mask, &st); err != nil {
		return err
	}
	if e.dir {
		e.size = -1 // папке размер не ставится: не обходим ради цифры
	} else {
		e.size = int64(st.Size)
	}
	e.mtime = time.Unix(st.Mtime.Sec, int64(st.Mtime.Nsec))
	if st.Mask&unix.STATX_BTIME != 0 {
		e.btime = time.Unix(st.Btime.Sec, int64(st.Btime.Nsec))
	}
	return nil
}
