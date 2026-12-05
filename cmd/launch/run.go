package main

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"

	tea "charm.land/bubbletea/v2"
)

// Запуск приложения — через systemd: «systemd-run --user --scope», юнит
// app-<id>-<случайное>.scope по спецификации XDG для systemd. Приложение
// живёт в своём юните и не зависит от окна лаунчера.

// launchedMsg — приложение id запущено (err == nil) или не запустилось.
type launchedMsg struct {
	id  string
	err error
}

// launch запускает приложение a в фоне.
func launch(a app) tea.Cmd {
	return func() tea.Msg { return launchedMsg{a.ID, start(a)} }
}

// start запускает приложение и не ждёт его.
func start(a app) error {
	argv := command(a)
	if _, err := exec.LookPath(argv[0]); err != nil {
		return fmt.Errorf("no %s", argv[0])
	}
	unit, err := unitName(a.ID)
	if err != nil {
		return err
	}
	args := append([]string{"--user", "--scope", "--quiet",
		"--unit=" + unit, "--description=" + a.Name, "--"}, argv...)
	cmd := exec.Command("systemd-run", args...)
	cmd.Env = cleanEnv(os.Environ())
	if home, err := os.UserHomeDir(); err == nil {
		cmd.Dir = home
	}
	// Своя сессия: приложение не получит сигнал, когда закроется
	// терминал лаунчера. Ввод и вывод — в никуда (nil), а не в окно
	// лаунчера.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return err
	}
	go cmd.Wait() // systemd-run --scope сам становится приложением: ждём, чтобы не осталось зомби
	return nil
}

// command — что запускать: Exec, а для Terminal=true — Exec в окне kitty.
// У такого окна app_id — id приложения: так лаунчер узнаёт его среди
// других окон kitty (windowsOf).
func command(a app) []string {
	if a.Terminal {
		return append([]string{"kitty", "--class", strings.TrimSuffix(a.ID, ".desktop")}, a.Exec...)
	}
	return a.Exec
}

// unitName — имя юнита: app-<id файла без .desktop, экранированный как
// systemd-escape>-<случайное>.scope.
func unitName(id string) (string, error) {
	var rnd [8]byte
	if _, err := rand.Read(rnd[:]); err != nil {
		return "", err
	}
	return "app-" + escapeUnit(strings.TrimSuffix(id, ".desktop")) + "-" + hex.EncodeToString(rnd[:]) + ".scope", nil
}

// escapeUnit экранирует строку для имени юнита, как systemd-escape:
// латиница, цифры, «:», «_» и «.» (не первой) остаются, остальное —
// \xNN по байтам. «-» тоже экранируется: в имени юнита это разделитель.
func escapeUnit(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		ok := c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' ||
			c == ':' || c == '_' || (c == '.' && i > 0)
		if ok {
			b.WriteByte(c)
		} else {
			fmt.Fprintf(&b, `\x%02x`, c)
		}
	}
	return b.String()
}

// cleanEnv — окружение для приложения без следов окна лаунчера: иначе
// приложение решит, что оно внутри этого терминала (kitty, TERM).
func cleanEnv(env []string) []string {
	var out []string
	for _, kv := range env {
		k, _, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(k, "KITTY_") {
			continue
		}
		switch k {
		case "TERM", "COLORTERM", "TERMINFO", "WINDOWID":
			continue
		}
		out = append(out, kv)
	}
	return out
}

// hideMsg — окно лаунчера спрятано (или не спряталось: err).
type hideMsg struct{ err error }

// hide прячет окно лаунчера: sway уносит его в scratchpad (та же схема,
// что у часов: окно живёт дальше, его просто не видно). Лаунчер запущен
// не в своём окне (в обычном терминале) — он просто выходит.
func hide() tea.Cmd {
	if os.Getenv("KITTY_WINDOW_ID") == "" {
		return tea.Quit
	}
	return func() tea.Msg {
		own, err := hideOwnWindow()
		if err == nil && !own {
			return tea.Quit()
		}
		return hideMsg{err}
	}
}

// hideOwnWindow уносит в scratchpad окно меню, если лаунчер работает в
// нём: окно с app_id меню, чей PID (kitty) — родительский для лаунчера.
// own — окно своё; нет — значит, лаунчер запущен в обычном терминале,
// и его окно прятать нельзя.
func hideOwnWindow() (own bool, err error) {
	sock := swaySocket()
	if sock == "" {
		return false, nil
	}
	tree, err := swayTree(sock)
	if err != nil {
		return false, err
	}
	pid := os.Getppid()
	w, _, ok := find(tree, func(n swayNode) bool { return n.AppID == AppID && n.PID == pid })
	if !ok {
		return false, nil
	}
	return true, swaymsg(sock, fmt.Sprintf("[con_id=%d] move scratchpad", w.ID))
}
