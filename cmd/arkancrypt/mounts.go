package main

import (
	"bufio"
	"os"
	"strconv"
	"strings"
)

// mountLine — строка /proc/PID/mountinfo: номер файловой системы (8:1), какая
// её папка смонтирована, куда, вид файловой системы и с какого устройства.
type mountLine struct{ dev, root, point, kind, source string }

// selfMounts — что смонтировано у нас. Переменная — для тестов.
var selfMounts = "/proc/self/mountinfo"

func readMounts(path string) []mountLine {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	var res []mountLine
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		// 36 35 98:0 /mnt1 /mnt2 rw,noatime master:1 - ext3 /dev/root rw
		left, right, ok := strings.Cut(sc.Text(), " - ")
		l, r := strings.Fields(left), strings.Fields(right)
		if !ok || len(l) < 5 || len(r) < 2 {
			continue
		}
		res = append(res, mountLine{l[2], unescape(l[3]), unescape(l[4]), r[0], unescape(r[1])})
	}
	return res
}

// unescape — имя из /proc (mountinfo, swaps): пробел, табуляция, перевод
// строки и обратная черта там записаны как \040, \011, \012 и \134.
func unescape(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+3 < len(s) {
			if n, err := strconv.ParseUint(s[i+1:i+4], 8, 8); err == nil {
				b.WriteByte(byte(n))
				i += 3
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// inside — path — сама папка dir или что-то внутри неё.
func inside(path, dir string) bool {
	return path == dir || dir == "/" || strings.HasPrefix(path, dir+"/")
}

// mountSource — устройство, на котором лежит файл path ("" — не узнать).
func mountSource(path string) string {
	best := mountLine{}
	for _, m := range readMounts(selfMounts) {
		if inside(path, m.point) && len(m.point) >= len(best.point) { // последний из равных — верхний
			best = m
		}
	}
	return best.source
}

// mountedInside — что смонтировано внутри mount: пока оно там, архив не
// отмонтировать.
func mountedInside(mount string) []mountLine {
	if mount == "" {
		return nil
	}
	var res []mountLine
	for _, m := range readMounts(selfMounts) {
		if m.point != mount && inside(m.point, mount) {
			res = append(res, m)
		}
	}
	return res
}
