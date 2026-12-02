// powermenu — утилита MagicOS: выход, сон, перезагрузка и выключение —
// сразу или отложенно, с обновлением перед выключением и автосном после
// выхода. Логика — internal/power.
//
//	powermenu           — строчная: меню прямо под командой в терминале;
//	powermenu --window  — то же в своём плавающем окне (его запускает
//	                      служба magicos-powermenu, sway ставит его в центр);
//	powermenu --toggle  — win+o: окна нет — открыть, есть — закрыть;
//	powermenu --logout  — shift+alt+o: выйти из системы сразу, без меню;
//	powermenu --forced  — принудительное меню sleep-saver (см. forced.go);
//	                      с --locked таймер выхода после закрытия не отменить.
package main

import (
	"fmt"
	"os"
	"os/exec"
	"time"

	tea "charm.land/bubbletea/v2"

	"magicos/internal/power"
	"magicos/internal/theme"
)

// WindowUnit — служба systemd пользователя с окном powermenu: через неё
// окно всегда одно.
const WindowUnit = "magicos-powermenu.service"

func main() {
	window, forced, locked := false, false, false
	switch {
	case len(os.Args) == 1:
	case len(os.Args) == 2 && os.Args[1] == "--window":
		window = true
	case len(os.Args) == 2 && os.Args[1] == "--forced":
		window, forced = true, true
	case len(os.Args) == 3 && os.Args[1] == "--forced" && os.Args[2] == "--locked":
		window, forced, locked = true, true, true
	case len(os.Args) == 2 && os.Args[1] == "--toggle":
		if err := toggle(); err != nil {
			fail(err)
		}
		return
	case len(os.Args) == 2 && os.Args[1] == "--logout":
		if err := logout(); err != nil {
			fail(err)
		}
		return
	default:
		fmt.Fprintln(os.Stderr, "usage: powermenu [--window | --toggle | --logout | --forced [--locked]]")
		os.Exit(2)
	}
	sys, err := connect()
	if err != nil {
		fail(err)
	}
	m := newModel(sys)
	m.window, m.forced, m.locked = window, forced, locked
	m.graphics = theme.GraphicsOK()
	if _, err := tea.NewProgram(m).Run(); err != nil {
		fail(err)
	}
}

// toggle — win+o: окно открыто — закрыть (остановить его службу), нет —
// открыть.
func toggle() error {
	if exec.Command("systemctl", "--user", "is-active", "--quiet", WindowUnit).Run() == nil {
		return exec.Command("systemctl", "--user", "stop", WindowUnit).Run()
	}
	exec.Command("systemctl", "--user", "reset-failed", WindowUnit).Run() // после неудачных запусков
	return exec.Command("systemctl", "--user", "start", WindowUnit).Run()
}

// logout — быстрый выход: сразу, автосон — как сейчас настроен. Как и
// выход из меню, отменяет назначенные действия.
func logout() error {
	sys, err := connect()
	if err != nil {
		return err
	}
	a, err := sys.mgr.Autosleep()
	if err != nil {
		return err
	}
	return sys.agent.With(func() error {
		return sys.mgr.Schedule(power.Request{Action: power.Logout, Autosleep: a}, time.Now())
	})
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, theme.New(true).Error.Render("powermenu: "+err.Error()))
	os.Exit(1)
}
