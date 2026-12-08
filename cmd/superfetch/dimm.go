package main

// dimm.go — планки памяти: данные читаются автоматически при старте.
//
// SMBIOS (dmidecode -t memory) без root не читается. При старте утилита
// запускает помощника /usr/lib/magicos/superfetch-helper через pkexec —
// без пароля: действие org.magicos.superfetch.memory разрешено в активной
// сессии (allow_active=yes, как у списка VPN в wifi). Помощник читает
// SMBIOS и печатает планки. Утилита пишет вывод помощника как есть в
// файл кэша ~/.cache/superfetch; повторный запуск полностью перезаписывает
// файл — никакой дельты, только свежий снимок. При запуске кэш читается;
// нет файла — строка планок «—».

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
)

const (
	// helperPath — куда пакет ставит помощника (PKGBUILD).
	helperPath = "/usr/lib/magicos/superfetch-helper"

	// dash — неизвестное значение, как в wifi.
	dash = "—"

	// errFor — сколько секунд показывать ошибку помощника под сводкой.
	errFor = 10 * time.Second

	// pkexecDenied — не разрешено: например, неактивная сессия (SSH).
	pkexecDenied = 127
)

// errNoHelper — помощник не установлен (пакет старый).
var errNoHelper = errors.New("helper is not installed")

// fetchDimm — при старте: pkexec запускает помощника (без пароля: действие
// разрешено в активной сессии). Вывод помощника пишется в кэш; строка
// планок обновляется сразу (dimmMsg → collect).
func fetchDimm() tea.Cmd {
	return func() tea.Msg {
		if _, err := os.Stat(helperPath); err != nil {
			return dimmMsg{errNoHelper} // помощника нет — запускать нечего
		}
		out, err := exec.Command("pkexec", "--disable-internal-agent", helperPath).Output()
		if err != nil {
			return dimmMsg{helperErr(err)}
		}
		return dimmMsg{writeCache(out)}
	}
}

// helperErr — коротко, почему не вышло (как в wifi).
func helperErr(err error) error {
	var ee *exec.ExitError
	if err == nil || !errors.As(err, &ee) {
		return err
	}
	if ee.ExitCode() == pkexecDenied {
		return errors.New("not allowed")
	}
	return fmt.Errorf("helper failed (exit %d)", ee.ExitCode())
}

// cachePath — файл кэша: ~/.cache/superfetch (os.UserCacheDir).
func cachePath() string {
	dir, err := os.UserCacheDir()
	if err != nil {
		dir = ".cache" // домашнего каталога нет — деваться некуда
	}
	return filepath.Join(dir, "superfetch")
}

// writeCache пишет вывод помощника как есть: повторный запуск полностью
// перезаписывает файл — никакой дельты, только свежий снимок.
func writeCache(data []byte) error {
	path := cachePath()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o644)
}

// dimm — строка планок: читает кэш. Нет файла — «—» (строка видна всегда:
// исключение из правила «пусто — строки нет»).
func dimm() []string {
	data, err := os.ReadFile(cachePath())
	if err != nil {
		return []string{dash}
	}
	var rows []string
	for _, line := range strings.Split(string(data), "\n") {
		var parts []string
		for _, f := range strings.Split(line, "\t") {
			if f = strings.TrimSpace(f); f != "" {
				parts = append(parts, f)
			}
		}
		if len(parts) > 0 {
			rows = append(rows, strings.Join(parts, " · "))
		}
	}
	if len(rows) == 0 {
		return []string{dash}
	}
	return rows
}
