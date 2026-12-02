package power

import (
	"bufio"
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// Updates — что ждёт обновления: сколько пакетов и какие из них — ядра
// (после них нужна перезагрузка).
type Updates struct {
	Count   int
	Kernels []string
}

// checkupdates — из pacman-contrib: синхронизирует свою временную копию
// базы пакетов (без root, системную не трогает) и печатает «имя старая ->
// новая» по строке на пакет. Код 2 — обновлений нет.
const checkupdates = "/usr/bin/checkupdates"

// modulesDir — модули ядер: в папке каждого установленного ядра файл
// pkgbase с именем его пакета. Так ядра узнаются без списка имён.
const modulesDir = "/usr/lib/modules"

// CheckUpdates — что ждёт обновления. Может идти несколько секунд: качает
// базу пакетов.
func CheckUpdates() (Updates, error) {
	out, err := exec.Command(checkupdates).Output()
	var ee *exec.ExitError
	if errors.As(err, &ee) && ee.ExitCode() == 2 {
		return Updates{}, nil
	}
	if err != nil {
		return Updates{}, err
	}
	return parseUpdates(out, Kernels()), nil
}

// parseUpdates — вывод checkupdates; kernels — имена пакетов ядер.
func parseUpdates(out []byte, kernels []string) Updates {
	var u Updates
	sc := bufio.NewScanner(bytes.NewReader(out))
	for sc.Scan() {
		name, _, _ := strings.Cut(strings.TrimSpace(sc.Text()), " ")
		if name == "" {
			continue
		}
		u.Count++
		if slices.Contains(kernels, name) {
			u.Kernels = append(u.Kernels, name)
		}
	}
	return u
}

// Kernels — имена пакетов установленных ядер.
func Kernels() []string {
	files, _ := filepath.Glob(filepath.Join(modulesDir, "*", "pkgbase"))
	var ks []string
	for _, f := range files {
		b, err := os.ReadFile(f)
		if k := strings.TrimSpace(string(b)); err == nil && k != "" && !slices.Contains(ks, k) {
			ks = append(ks, k)
		}
	}
	return ks
}

// Boot — когда загрузилась система (по /proc/uptime); нулевое — не узнали.
func Boot(now time.Time) time.Time {
	b, err := os.ReadFile("/proc/uptime")
	if err != nil {
		return time.Time{}
	}
	f := strings.Fields(string(b))
	if len(f) == 0 {
		return time.Time{}
	}
	d, err := time.ParseDuration(f[0] + "s")
	if err != nil {
		return time.Time{}
	}
	return now.Add(-d)
}
