package main

import (
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
)

// Изменение размера раздела, чтение: до какого размера раздел можно сжать.
// Знает файловые системы ntfs (Windows), ext4 и btrfs — их программы есть в
// образе Arch (ntfsprogs, e2fsprogs, btrfs-progs). Ничего не меняет: btrfs
// для подсчёта подключается только для чтения и сразу отключается.
//
// Нельзя менять размер смонтированного, зашифрованного (BitLocker, LUKS),
// раздела EFI и незнакомых файловых систем — тогда вместо размера короткая
// причина, её видно у строки.

// resizeMargin — запас сверх занятого: сжатой системе нужно место на
// обновления и временные файлы. Не меньше resizeMarginMin.
const (
	resizeMarginPct = 10
	resizeMarginMin = 2 << 30
)

// runOut — запустить программу и вернуть весь её вывод; тесты подменяют.
var runOut = func(name string, args ...string) ([]byte, error) {
	return exec.Command(name, args...).CombinedOutput()
}

// probeDir — где на время подсчёта подключается btrfs; тесты подменяют.
var probeDir = func() (string, error) { return os.MkdirTemp("", "magicos-probe-") }

// resizable — можно ли вообще менять размер куска; "" — можно, иначе почему
// нет (коротко, для строки).
func resizable(s segment) string {
	switch {
	case s.kind != segPart:
		return "not a partition"
	case s.busy:
		return s.name + " is in use"
	case s.bitlocker():
		return "bitlocker: resize it in windows"
	case s.esp:
		return "efi partition: keep its size"
	}
	switch s.fs {
	case "ntfs", "ext4", "btrfs":
		return ""
	case "crypto_LUKS":
		return "encrypted: can't resize"
	case "":
		return "unknown filesystem: can't resize"
	}
	return s.fs + ": can't resize"
}

// fsMinSize — сколько байт занимает файловая система: меньше сжать нельзя.
// Иначе — почему нет (коротко).
func fsMinSize(s segment) (uint64, string) {
	if why := resizable(s); why != "" {
		return 0, why
	}
	switch s.fs {
	case "ntfs":
		return ntfsMin(s.path)
	case "ext4":
		return ext4Min(s.path)
	}
	return btrfsMin(s.path)
}

// shrinkMin — до какого размера можно сжать раздел: занятое плюс запас,
// целыми МиБ, но не больше самого раздела. Иначе — почему нельзя.
func shrinkMin(s segment) (uint64, string) {
	used, why := fsMinSize(s)
	if why != "" {
		return 0, why
	}
	margin := max(used/100*resizeMarginPct, resizeMarginMin)
	low := (used + margin + mib - 1) / mib * mib
	if low >= s.size() {
		return 0, s.name + " is full: nothing to free"
	}
	return low, ""
}

// growMax — до какого размера можно расширить раздел si на диске d: на всё
// свободное место сразу за ним. Начало раздела не двигается. 0 — некуда.
func growMax(d disk, si int) uint64 {
	if si+1 >= len(d.segs) || d.segs[si+1].kind != segFree {
		return 0
	}
	return d.segs[si+1].end - d.segs[si].start
}

// ntfsResizeRe — строка ntfsresize --info: «You might resize at N bytes …».
var ntfsResizeRe = regexp.MustCompile(`You might resize at (\d+) bytes`)

// ntfsMin — ntfsresize --info: проверяет том и считает занятое. Windows в
// гибернации или после быстрого выключения ntfsresize не трогает — тогда
// Windows нужно выключить полностью.
func ntfsMin(dev string) (uint64, string) {
	out, err := runOut("ntfsresize", "--info", "--no-progress-bar", dev)
	text := string(out)
	low := strings.ToLower(text)
	switch {
	case strings.Contains(low, "hibernat"), strings.Contains(low, "unsafe state"), strings.Contains(low, "fast restart"):
		return 0, "windows is not shut down fully: turn off fast startup"
	case strings.Contains(low, "chkdsk"), strings.Contains(low, "inconsistent"):
		return 0, "ntfs needs a check: run chkdsk in windows"
	}
	if m := ntfsResizeRe.FindStringSubmatch(text); m != nil {
		if n, perr := strconv.ParseUint(m[1], 10, 64); perr == nil {
			return n, ""
		}
	}
	return 0, "ntfsresize: " + lastLine(text, err)
}

// ext4Min — resize2fs -P (в блоках файловой системы) × размер блока из
// dumpe2fs -h.
func ext4Min(dev string) (uint64, string) {
	out, err := runOut("resize2fs", "-P", dev)
	blocks, ok := numAfter(string(out), "Estimated minimum size of the filesystem:")
	if !ok {
		return 0, "resize2fs: " + lastLine(string(out), err)
	}
	out, err = runOut("dumpe2fs", "-h", dev)
	bs, ok := numAfter(string(out), "Block size:")
	if !ok || bs == 0 {
		return 0, "dumpe2fs: " + lastLine(string(out), err)
	}
	return blocks * bs, ""
}

// btrfsMin — btrfs считает минимум только у подключённой файловой системы:
// подключаем только для чтения и без повтора журнала (nologreplay — на
// диск ничего не пишется) и сразу отключаем.
func btrfsMin(dev string) (uint64, string) {
	dir, err := probeDir()
	if err != nil {
		return 0, err.Error()
	}
	defer os.Remove(dir)
	if out, err := runOut("mount", "-t", "btrfs", "-o", "ro,nologreplay", dev, dir); err != nil {
		return 0, "mount: " + lastLine(string(out), err)
	}
	defer runOut("umount", dir)
	out, err := runOut("btrfs", "inspect-internal", "min-dev-size", dir)
	f := strings.Fields(string(out))
	if err == nil && len(f) >= 2 && f[1] == "bytes" {
		if n, perr := strconv.ParseUint(f[0], 10, 64); perr == nil {
			return n, ""
		}
	}
	return 0, "btrfs: " + lastLine(string(out), err)
}

// numAfter — число после подписи label в выводе программы.
func numAfter(text, label string) (uint64, bool) {
	for _, l := range strings.Split(text, "\n") {
		if rest, ok := strings.CutPrefix(strings.TrimSpace(l), label); ok {
			n, err := strconv.ParseUint(strings.TrimSpace(rest), 10, 64)
			return n, err == nil
		}
	}
	return 0, false
}

// lastLine — последняя непустая строка вывода (обычно там ошибка), иначе
// сама ошибка.
func lastLine(text string, err error) string {
	lines := strings.Split(strings.TrimSpace(text), "\n")
	if l := strings.TrimSpace(lines[len(lines)-1]); l != "" {
		return l
	}
	if err != nil {
		return err.Error()
	}
	return "no answer"
}
