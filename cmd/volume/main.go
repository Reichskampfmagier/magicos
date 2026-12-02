// volume — утилита MagicOS для звука. Звук ведёт PipeWire, утилита
// показывает и меняет его состояние через pactl (pulse.go). Своих служб нет.
//
//	volume           — строчная: блок прямо под командой в терминале;
//	volume --window  — окно с вкладками output, input и apps (его запускает
//	                   служба magicos-volume, sway ставит его в центр);
//	volume --toggle  — win+shift+v: окна нет — открыть, есть — закрыть.
package main

import (
	"fmt"
	"os"
	"os/exec"

	tea "charm.land/bubbletea/v2"

	"magicos/internal/theme"
)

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
		fmt.Fprintln(os.Stderr, "usage: volume [--window | --toggle]")
		os.Exit(2)
	}
	m := newModel(newPulse())
	m.window, m.meters = window, true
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
	fmt.Fprintln(os.Stderr, theme.New(true).Error.Render("volume: "+err.Error()))
	os.Exit(1)
}
