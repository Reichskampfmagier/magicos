package main

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"magicos/internal/theme"
)

// holder — процесс, который держит файл внутри архива: как у fuser -m —
// открытые файлы и сокеты, текущая папка, корень, запущенная программа и
// файлы, отображённые в память (/proc/PID/maps).
type holder struct {
	PID  int // 0 — не процесс: смонтированное в архиве (nested)
	Name string
	File string // какой файл (первый найденный)
}

// holders — свои процессы, держащие файлы под mount. Чужие процессы (другого
// пользователя, root) не видны: если размонтирование откажет, а своих
// держателей нет, — это errHeldOthers.
func holders(mount string) []holder {
	if mount == "" {
		return nil
	}
	return scanHolders("/proc", mount, os.Getpid())
}

func scanHolders(proc, mount string, self int) []holder {
	dev := ""
	for _, m := range readMounts(proc + "/self/mountinfo") {
		if m.point == mount {
			dev = m.dev
		}
	}
	return scanDev(proc, mount, dev, self)
}

// scanDev — то же; dev — номер файловой системы архива. У программы в
// песочнице (flatpak, bwrap, контейнер) своё дерево папок, и архив в нём
// бывает под другим именем: оно — из её же списка монтирований, по dev.
func scanDev(proc, mount, dev string, self int) []holder {
	ns, _ := os.Readlink(proc + "/self/ns/mnt")
	socks := unixSockets(proc + "/net/unix")
	var res []holder
	entries, _ := os.ReadDir(proc)
	buf := &bytes.Buffer{}
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil || pid == self {
			continue
		}
		dir := filepath.Join(proc, e.Name())
		points := []mountLine{{point: mount}}
		if n, err := os.Readlink(dir + "/ns/mnt"); err == nil && n != ns && dev != "" {
			points = nil
			for _, m := range readMounts(dir + "/mountinfo") {
				if m.dev == dev {
					points = append(points, m)
				}
			}
		}
		if file := heldFile(dir, mount, points, socks, buf); file != "" {
			res = append(res, holder{PID: pid, Name: procName(dir), File: file})
		}
	}
	slices.SortFunc(res, func(a, b holder) int { return a.PID - b.PID })
	return res
}

// heldFile — файл архива, который держит процесс (dir — его папка в /proc);
// "" — не держит. points — где архив в дереве папок этого процесса; путь
// возвращается наш, от mount. socks — какой сокет в каком файле (unixSockets).
// buf — общий для всех процессов: карты памяти большие, а читаются каждую
// секунду.
func heldFile(dir, mount string, points []mountLine, socks map[string]string, buf *bytes.Buffer) string {
	if len(points) == 0 {
		return ""
	}
	under := func(p string) string {
		p = filepath.Clean(strings.TrimSuffix(p, " (deleted)"))
		for _, m := range points {
			if inside(p, m.point) {
				return filepath.Join(mount, m.root, strings.TrimPrefix(p, m.point))
			}
		}
		return ""
	}
	if fds, err := os.ReadDir(dir + "/fd"); err == nil {
		for _, fd := range fds {
			p, err := os.Readlink(dir + "/fd/" + fd.Name())
			if err != nil {
				continue
			}
			if s, ok := socks[p]; ok {
				p = s
			}
			if strings.HasPrefix(p, "/") {
				if f := under(p); f != "" {
					return f
				}
			}
		}
	}
	for _, l := range []string{"cwd", "root", "exe"} {
		if p, err := os.Readlink(dir + "/" + l); err == nil {
			if f := under(p); f != "" {
				return f
			}
		}
	}
	f, err := os.Open(dir + "/maps")
	if err != nil {
		return ""
	}
	defer f.Close()
	buf.Reset()
	if _, err := io.Copy(buf, f); err != nil {
		return ""
	}
	for _, m := range points {
		if !bytes.Contains(buf.Bytes(), []byte(m.point)) {
			continue // почти всегда: разбирать строки незачем
		}
		for l := range bytes.Lines(buf.Bytes()) {
			if i := bytes.IndexByte(l, '/'); i >= 0 {
				if f := under(string(bytes.TrimRight(l[i:], "\n"))); f != "" {
					return f
				}
			}
		}
	}
	return ""
}

// unixSockets — сокеты с именем в файловой системе: «socket:[N]», как их
// называет /proc/PID/fd, — и файл. Программа, которая ждёт соединений в таком
// файле, держит архив, а в её списке открытого имени файла нет.
func unixSockets(file string) map[string]string {
	b, err := os.ReadFile(file)
	if err != nil {
		return nil
	}
	res := map[string]string{}
	for l := range strings.Lines(string(b)) {
		// …: 00000002 00000000 00010000 0001 01 22016 /run/user/1000/bus
		head, name, ok := strings.Cut(strings.TrimRight(l, "\n"), " /")
		if f := strings.Fields(head); ok && len(f) == 7 {
			res["socket:["+f[6]+"]"] = "/" + name
		}
	}
	return res
}

// suspects и pinned — hidden и pinners для этого компьютера. Переменные: в
// тестах по ним убивают процессы, и чужих там быть не должно.
var (
	suspects = func(since time.Time) []holder { return hidden("/proc", since) }
	pinned   = func(names []string) []holder { return pinners("/proc", names) }
)

// hidesFiles — вместо файла у программы, которая не показывает, что держит:
// она под подозрением, но не поймана.
const hidesFiles = "hides its files"

// hidden — свои процессы, которые не показывают, что у них открыто
// (запретили себе дамп памяти: KeePassXC, ssh-agent), запущенные после since —
// когда открыли архив. Архив никто не держит, а отмонтировать его не дают —
// скорее всего, это один из них: запущенный из папки архива. Оболочка сеанса
// и сам arkancrypt не в счёт.
func hidden(proc string, since time.Time) []holder {
	if since.IsZero() {
		return nil
	}
	mine := ancestors(proc, os.Getpid())
	uid := strconv.Itoa(os.Getuid())
	var res []holder
	entries, _ := os.ReadDir(proc)
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil || mine[pid] {
			continue
		}
		dir := filepath.Join(proc, e.Name())
		if _, err := os.ReadDir(dir + "/fd"); !errors.Is(err, os.ErrPermission) {
			continue
		}
		name := procName(dir)
		switch name {
		case "sway", "systemd", "(sd-pam)", "arkancrypt":
			continue
		}
		if st := procStat(dir); len(st) == 0 || st[0] == "Z" { // уже умер, но родитель об этом не узнал
			continue
		}
		if procUID(dir) == uid && !startedAt(dir).Before(since.Add(-time.Second)) {
			res = append(res, holder{PID: pid, Name: name, File: hidesFiles})
		}
	}
	return res
}

// pinners — свои процессы, у которых архив смонтирован в отдельном дереве
// папок (контейнер с папкой архива): у нас он уже отмонтирован, а ядро держит
// его расшифрованным, пока они живы. sources — имена его устройства.
func pinners(proc string, sources []string) []holder {
	ns, _ := os.Readlink(proc + "/self/ns/mnt")
	var res []holder
	entries, _ := os.ReadDir(proc)
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		dir := filepath.Join(proc, e.Name())
		if n, err := os.Readlink(dir + "/ns/mnt"); err != nil || n == ns {
			continue
		}
		for _, m := range readMounts(dir + "/mountinfo") {
			if slices.Contains(sources, m.source) {
				res = append(res, holder{PID: pid, Name: procName(dir), File: m.point})
				break
			}
		}
	}
	return res
}

// procUID — чей процесс, если все его номера пользователя одинаковы; иначе
// "" (программа с чужими правами).
func procUID(dir string) string {
	b, err := os.ReadFile(dir + "/status")
	if err != nil {
		return ""
	}
	for l := range strings.Lines(string(b)) {
		if ids, ok := strings.CutPrefix(l, "Uid:"); ok {
			if f := strings.Fields(ids); len(f) == 4 && f[0] == f[1] && f[0] == f[2] && f[0] == f[3] {
				return f[0]
			}
		}
	}
	return ""
}

// procStat — поля /proc/PID/stat после имени процесса: состояние, родитель…
// Имя бывает со скобками и пробелами — берём после последней скобки.
func procStat(dir string) []string {
	b, err := os.ReadFile(dir + "/stat")
	if err != nil {
		return nil
	}
	return strings.Fields(string(b[bytes.LastIndexByte(b, ')')+1:]))
}

// startedAt — когда процесс запущен (ноль — не узнать).
func startedAt(dir string) time.Time {
	f := procStat(dir)
	if len(f) < 20 {
		return time.Time{}
	}
	ticks, err := strconv.ParseInt(f[19], 10, 64) // сотые доли секунды от включения компьютера
	var up unix.Timespec
	if err != nil || unix.ClockGettime(unix.CLOCK_BOOTTIME, &up) != nil {
		return time.Time{}
	}
	return time.Now().Add(-time.Duration(up.Nano())).Add(time.Duration(ticks) * 10 * time.Millisecond)
}

func procName(dir string) string {
	b, err := os.ReadFile(dir + "/comm")
	if err != nil {
		return "?"
	}
	return theme.Safe(strings.TrimSpace(string(b)))
}
