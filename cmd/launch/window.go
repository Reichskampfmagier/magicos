package main

import (
	"os"
	"path/filepath"
	"slices"
)

// Окно лаунчера — kitten quick-access-terminal: свой экземпляр (группа
// Group) со своим конфигом (ConfName), запускается скрытым и
// показывается и прячется повторным вызовом.

const (
	// Group — группа экземпляра quick-access-terminal: у компактного
	// терминала своя (quick-access), окна не мешают друг другу.
	Group = "magicos-launch"
	// ConfName — конфиг окна в папках настроек XDG.
	ConfName = "kitty/magicos-launch.conf"
	// SocketName — сокет удалённого управления окна в $XDG_RUNTIME_DIR.
	SocketName = "magicos-launch.sock"
)

// kittenArgs — команда kitten для окна лаунчера. hidden — запустить
// скрытым (служба при входе); иначе — показать или спрятать, а если
// лаунчер не запущен — запустить видимым. self — программа лаунчера.
func kittenArgs(confs []string, runtimeDir, self string, hidden bool) []string {
	args := []string{"kitten", "quick-access-terminal", "--instance-group", Group}
	for _, c := range confs {
		args = append(args, "-c", c)
	}
	if hidden {
		args = append(args, "-o", "start_as_hidden=yes")
	}
	if runtimeDir != "" {
		args = append(args, "--listen-on", "unix:"+filepath.Join(runtimeDir, SocketName))
	}
	return append(args, self)
}

// confFiles — конфиги окна по порядку: системный (из $XDG_CONFIG_DIRS,
// /etc/xdg), потом свой ($XDG_CONFIG_HOME); следующий главнее.
func confFiles() []string {
	dirs := filepath.SplitList(os.Getenv("XDG_CONFIG_DIRS"))
	if len(dirs) == 0 {
		dirs = []string{"/etc/xdg"}
	}
	home := os.Getenv("XDG_CONFIG_HOME")
	if home == "" {
		if h, err := os.UserHomeDir(); err == nil {
			home = filepath.Join(h, ".config")
		}
	}
	// В $XDG_CONFIG_DIRS первая папка главнее: читать — с конца.
	var out []string
	order := slices.Clone(dirs)
	slices.Reverse(order)
	for _, d := range append(order, home) {
		if d == "" {
			continue
		}
		p := filepath.Join(d, ConfName)
		if _, err := os.Stat(p); err == nil {
			out = append(out, p)
		}
	}
	return out
}
