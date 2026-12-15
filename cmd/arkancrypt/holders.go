package main

import (
	"bufio"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// holder — процесс, который держит файл внутри архива: как у fuser -m —
// открытые файлы, текущая папка, корень, запущенная программа и файлы,
// отображённые в память (/proc/PID/maps).
type holder struct {
	PID  int
	Name string
	File string // какой файл (первый найденный)
}

// holders — свои процессы, держащие файлы под mount. Чужие процессы (другого
// пользователя, root) не видны: если размонтирование откажет, а своих
// держателей нет, — это «held by another user».
func holders(mount string) []holder {
	if mount == "" {
		return nil
	}
	return scanHolders("/proc", mount, os.Getpid())
}

func scanHolders(proc, mount string, self int) []holder {
	under := func(p string) bool {
		p = filepath.Clean(strings.TrimSuffix(p, " (deleted)"))
		return p == mount || strings.HasPrefix(p, mount+"/")
	}
	var res []holder
	entries, _ := os.ReadDir(proc)
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil || pid == self {
			continue
		}
		dir := filepath.Join(proc, e.Name())
		file := ""
		check := func(p string) bool {
			if under(p) {
				file = p
				return true
			}
			return false
		}
		found := false
		if fds, err := os.ReadDir(dir + "/fd"); err == nil {
			for _, fd := range fds {
				if p, err := os.Readlink(dir + "/fd/" + fd.Name()); err == nil && check(p) {
					found = true
					break
				}
			}
		}
		for _, l := range []string{"cwd", "root", "exe"} {
			if found {
				break
			}
			if p, err := os.Readlink(dir + "/" + l); err == nil && check(p) {
				found = true
			}
		}
		if !found {
			for _, p := range mappedFiles(dir + "/maps") {
				if check(p) {
					found = true
					break
				}
			}
		}
		if found {
			res = append(res, holder{PID: pid, Name: procName(dir), File: filepath.Clean(strings.TrimSuffix(file, " (deleted)"))})
		}
	}
	slices.SortFunc(res, func(a, b holder) int { return a.PID - b.PID })
	return res
}

// mappedFiles — файлы, отображённые в память процесса.
func mappedFiles(path string) []string {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	var res []string
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if i := strings.IndexByte(sc.Text(), '/'); i >= 0 {
			res = append(res, sc.Text()[i:])
		}
	}
	return res
}

func procName(dir string) string {
	b, err := os.ReadFile(dir + "/comm")
	if err != nil {
		return "?"
	}
	return strings.TrimSpace(string(b))
}
