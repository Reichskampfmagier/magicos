package main

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"magicos/internal/theme"
)

// Здоровье архива — счётчики ошибок btrfs внутри него: записи, чтения,
// сброса на диск, повреждения данных (контрольные суммы) и поколений.
// Ядро считает их с момента создания файловой системы и хранит в ней же;
// читаются они без root из /sys/fs/btrfs/<UUID>/devinfo/*/error_stats.
// Пока архив не открыт, файловой системы не видно — здоровье неизвестно.
// Файловая система только для чтения — тоже плохо (кончилось место или
// ошибка): это показывает read-only.

// SysBtrfs — где ядро показывает файловые системы btrfs.
var SysBtrfs = "/sys/fs/btrfs"

// health — что известно о здоровье.
type health struct {
	known bool
	errs  map[string]int // ненулевые счётчики: read, write, flush, corruption, generation
}

func (h health) total() int {
	n := 0
	for _, v := range h.errs {
		n += v
	}
	return n
}

// readHealth — счётчики ошибок файловой системы uuid.
func readHealth(uuid string) health {
	if uuid == "" {
		return health{}
	}
	files, _ := filepath.Glob(filepath.Join(SysBtrfs, uuid, "devinfo", "*", "error_stats"))
	if len(files) == 0 {
		return health{}
	}
	h := health{known: true, errs: map[string]int{}}
	for _, f := range files {
		fh, err := os.Open(f)
		if err != nil {
			return health{}
		}
		sc := bufio.NewScanner(fh)
		for sc.Scan() {
			name, val, ok := strings.Cut(sc.Text(), " ")
			n, err := strconv.Atoi(strings.TrimSpace(val))
			if !ok || err != nil || n == 0 {
				continue
			}
			h.errs[strings.TrimSuffix(name, "_errs")] += n
		}
		fh.Close()
	}
	return h
}

// healthView — здоровье словом: состояние (цвет и глиф), слово и тусклое
// пояснение.
func (sn snapshot) healthView() (theme.State, string, string) {
	switch {
	case sn.s.Stage != stMounted || sn.s.Other || !sn.health.known:
		return theme.Inactive, "unknown", ""
	case sn.ro:
		return theme.Error, "read-only", ""
	case sn.health.total() > 0:
		var parts []string
		for _, k := range []string{"read", "write", "flush", "corruption", "generation"} {
			if v := sn.health.errs[k]; v > 0 {
				parts = append(parts, fmt.Sprintf("%s %d", k, v))
			}
		}
		word := "1 error"
		if n := sn.health.total(); n > 1 {
			word = strconv.Itoa(n) + " errors"
		}
		return theme.Error, word, strings.Join(parts, " · ")
	}
	return theme.Active, "ok", ""
}
