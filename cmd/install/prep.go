package main

import (
	"errors"
	"fmt"
	"io"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// Подготовка диска перед archinstall — то, чего он не умеет: изменить
// размер раздела (пометки шага space, partsize.go) и создать служебный
// раздел GRUB на диске GPT без UEFI (bios_grub, этап 5). Шаги — по порядку,
// вывод — в окно установки; шаг не вышел — дальше ничего, archinstall не
// запускается, диск остаётся как после последнего удачного шага.
//
// Сжать: сначала файловую систему, потом раздел. Расширить — наоборот.
// Начало раздела не двигается никогда. Раздел меняет sfdisk -N (одну
// строку таблицы, остальные не трогает), ядро узнаёт о нём от partx -u.

// prepStep — шаг подготовки: подпись и команда.
type prepStep struct {
	say   string   // строка в окне установки
	argv  []string // команда
	stdin string   // что ей ввести (ntfsresize спрашивает «y/n», sfdisk ждёт строку раздела)
	okMax int      // наибольший удачный код выхода (у e2fsck 1 — «исправил»)
}

func (s prepStep) String() string {
	return strings.Join(s.argv, " ")
}

// prepMount — куда btrfs подключается для изменения размера.
var prepMount = "/run/magicos-install/mnt"

// prepCommand — команда шага; тесты подменяют.
var prepCommand = exec.Command

// prepSteps — все шаги подготовки по порядку: изменения размера по дискам,
// по порядку разделов.
func (m model) prepSteps() ([]prepStep, error) {
	f := &m.space
	var out []prepStep
	for _, d := range f.disks {
		var paths []string
		for _, s := range d.segs {
			if _, ok := f.resized[s.path]; ok && s.kind == segPart {
				paths = append(paths, s.path)
			}
		}
		sort.Strings(paths)
		for _, p := range paths {
			s := d.segs[d.seg(p)]
			steps, err := resizeSteps(d, s, f.resized[p])
			if err != nil {
				return nil, err
			}
			out = append(out, steps...)
		}
	}
	if f.linux.ok && f.bootPlan().biosGrub {
		out = append(out, biosGrubSteps(f.disks[f.linux.disk], f.linux)...)
	}
	return out, nil
}

// biosGrubSteps — служебный раздел GRUB (1M) в начале места под Linux на
// диске GPT без UEFI: archinstall его не создаёт, а без него GRUB на GPT
// не встаёт. Его разделы идут сразу за ним (config.go).
func biosGrubSteps(d disk, r region) []prepStep {
	start := (r.start + mib - 1) / mib * mib
	line := "start=" + strconv.FormatUint(start/d.logSec, 10) + ", size=" + strconv.FormatUint(mib/d.logSec, 10) +
		", type=" + strings.ToUpper(biosBootGUID) + "\n"
	return []prepStep{
		{say: "creating bios boot partition on " + d.name, argv: []string{"sfdisk", "--no-reread", "--append", d.path}, stdin: line},
		{argv: []string{"partx", "-u", d.path}},
		{argv: []string{"udevadm", "settle"}},
	}
}

// resizeSteps — шаги изменения размера раздела s диска d.
func resizeSteps(d disk, s segment, op resizeOp) ([]prepStep, error) {
	if s.partn == 0 {
		return nil, fmt.Errorf("%s: unknown partition number", s.name)
	}
	if op.to%d.logSec != 0 {
		return nil, fmt.Errorf("%s: size is not whole sectors", s.name)
	}
	size := strconv.FormatUint(op.to, 10)
	table := []prepStep{
		{say: "resizing partition " + s.name, argv: []string{"sfdisk", "--no-reread", "-N", strconv.Itoa(s.partn), d.path},
			stdin: "," + strconv.FormatUint(op.to/d.logSec, 10) + "\n"},
		{argv: []string{"partx", "-u", d.path}},
		{argv: []string{"udevadm", "settle"}},
	}
	var fs []prepStep
	shrink := op.to < op.from
	switch s.fs {
	case "ntfs":
		args := []string{"ntfsresize", "--no-progress-bar"}
		if shrink {
			args = append(args, "-s", size)
		}
		fs = []prepStep{
			{say: "checking ntfs on " + s.name, argv: append(append([]string{}, args...), "-n", s.path)},
			{say: "resizing ntfs on " + s.name, argv: append(append([]string{}, args...), s.path), stdin: "y\n"},
		}
	case "ext4":
		args := []string{"resize2fs", s.path}
		if shrink {
			args = append(args, strconv.FormatUint(op.to/1024, 10)+"K")
		}
		fs = []prepStep{
			{say: "checking ext4 on " + s.name, argv: []string{"e2fsck", "-f", "-p", s.path}, okMax: 1},
			{say: "resizing ext4 on " + s.name, argv: args},
		}
	case "btrfs":
		to := size
		if !shrink {
			to = "max"
		}
		fs = []prepStep{
			{argv: []string{"mkdir", "-p", prepMount}},
			{say: "resizing btrfs on " + s.name, argv: []string{"mount", "-t", "btrfs", s.path, prepMount}},
			{argv: []string{"btrfs", "filesystem", "resize", to, prepMount}},
			{argv: []string{"umount", prepMount}},
		}
	default:
		return nil, fmt.Errorf("%s: can't resize %s", s.name, s.fs)
	}
	if shrink {
		return append(fs, table...), nil
	}
	return append(table, fs...), nil
}

// runPrep — выполнить шаги по порядку; вывод — в w. Не вышло — ошибка с
// командой.
func runPrep(steps []prepStep, w io.Writer) error {
	for _, s := range steps {
		if s.say != "" {
			fmt.Fprintln(w, s.say)
		}
		cmd := prepCommand(s.argv[0], s.argv[1:]...)
		cmd.Stdout, cmd.Stderr = w, w
		if s.stdin != "" {
			cmd.Stdin = strings.NewReader(s.stdin)
		}
		err := cmd.Run()
		var exit *exec.ExitError
		if errors.As(err, &exit) && exit.ExitCode() <= s.okMax {
			err = nil
		}
		if err != nil {
			return fmt.Errorf("%s: %w", filepath.Base(s.argv[0]), err)
		}
	}
	return nil
}
