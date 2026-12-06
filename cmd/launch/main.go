// launch — меню запуска приложений MagicOS (win+d).
//
//	launch          — само меню (в окне, которое держит служба magicos-launch)
//	launch --toggle — win+d: показать, спрятать или перенести окно меню
//	launch --list   — какие приложения видит лаунчер
//
// Окно — обычное плавающее kitty-окно (правило sway), его держит скрытым
// в scratchpad служба magicos-launch; win+d показывает и прячет его через
// sway (internal/menuwin) — та же схема, что у часов.
package main

import (
	"fmt"
	"os"

	tea "charm.land/bubbletea/v2"

	"magicos/internal/theme"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "--list" { // что видит лаунчер: проверка списка
		for _, a := range loadApps(systemEnv()) {
			fmt.Printf("%-40s %-30s %q\n", a.ID, a.Name, a.Exec)
		}
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "--toggle" {
		if err := menu.Toggle(true); err != nil {
			fmt.Fprintln(os.Stderr, "launch: "+err.Error())
			os.Exit(1)
		}
		return
	}
	st, err := loadState()
	if _, err := tea.NewProgram(newModel(loadApps(systemEnv()), st, err)).Run(); err != nil {
		fail(err)
	}
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, theme.New(true).Error.Render("launch: "+err.Error()))
	os.Exit(1)
}
