package main

import (
	"bufio"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// usage ищет процессы, которые держат файлы в указанных точках монтирования:
// рабочая папка, открытые файлы, запущенная программа, подгруженные
// библиотеки. Возвращает для каждой занятой точки список имён процессов.
//
// Данные — из /proc. Без root видны только свои процессы; если флешку
// держит чужой процесс, это всплывёт ошибкой «busy» при отмонтировании.
func usage(mounts []string) map[string][]string {
	if len(mounts) == 0 {
		return nil
	}
	under := func(p string) string {
		for _, m := range mounts {
			if p == m || strings.HasPrefix(p, m+"/") {
				return m
			}
		}
		return ""
	}

	found := map[string]map[string]bool{}
	add := func(mount, name string) {
		if found[mount] == nil {
			found[mount] = map[string]bool{}
		}
		found[mount][name] = true
	}

	entries, _ := os.ReadDir("/proc")
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil || pid == os.Getpid() {
			continue
		}
		dir := "/proc/" + e.Name()
		var paths []string
		for _, l := range []string{"cwd", "root", "exe"} {
			if p, err := os.Readlink(dir + "/" + l); err == nil {
				paths = append(paths, p)
			}
		}
		if fds, err := os.ReadDir(dir + "/fd"); err == nil {
			for _, fd := range fds {
				if p, err := os.Readlink(dir + "/fd/" + fd.Name()); err == nil {
					paths = append(paths, p)
				}
			}
		}
		paths = append(paths, mappedFiles(dir+"/maps")...)

		for _, p := range paths {
			if m := under(filepath.Clean(p)); m != "" {
				add(m, procName(dir))
			}
		}
	}

	res := map[string][]string{}
	for m, names := range found {
		for n := range names {
			res[m] = append(res[m], n)
		}
		slices.Sort(res[m])
	}
	return res
}

// mappedFiles — файлы, подгруженные в память процесса (программы, библиотеки).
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
			res = append(res, strings.TrimSuffix(sc.Text()[i:], " (deleted)"))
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
