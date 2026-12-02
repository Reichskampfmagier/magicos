// wifi — утилита MagicOS для Wi-Fi. Wi-Fi ведёт iwd, утилита показывает и
// меняет его состояние по D-Bus. Своих служб нет.
//
//	wifi           — строчная: блок прямо под командой в терминале;
//	wifi --window  — то же в своём плавающем окне с рамкой (его запускает
//	                 служба magicos-wifi, sway ставит его в центр);
//	wifi --toggle  — окна нет — открыть, есть — закрыть.
package main

import (
	"fmt"
	"os"
	"os/exec"

	tea "charm.land/bubbletea/v2"

	"magicos/internal/theme"
)

// WindowUnit — служба systemd пользователя с окном wifi: через неё окно
// всегда одно.
const WindowUnit = "magicos-wifi.service"

func main() {
	window := false
	switch {
	case len(os.Args) == 1:
	case len(os.Args) == 2 && os.Args[1] == "--window":
		window = true
	case len(os.Args) == 2 && os.Args[1] == "--toggle":
		if err := toggle(); err != nil {
			fail(err)
		}
		return
	default:
		fmt.Fprintln(os.Stderr, "usage: wifi [--window | --toggle]")
		os.Exit(2)
	}
	w, err := watch()
	if err != nil {
		fail(err)
	}
	m := newModel(w)
	m.window = window
	// Строчная — без alt-screen: блок рисуется прямо под командой.
	if _, err := tea.NewProgram(m).Run(); err != nil {
		fail(err)
	}
}

// toggle — окно открыто — закрыть (остановить его службу), нет — открыть.
func toggle() error {
	if exec.Command("systemctl", "--user", "is-active", "--quiet", WindowUnit).Run() == nil {
		return exec.Command("systemctl", "--user", "stop", WindowUnit).Run()
	}
	exec.Command("systemctl", "--user", "reset-failed", WindowUnit).Run() // после неудачных запусков
	return exec.Command("systemctl", "--user", "start", WindowUnit).Run()
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, theme.New(true).Error.Render("wifi: "+err.Error()))
	os.Exit(1)
}
