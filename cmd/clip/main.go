// clip — история буфера обмена MagicOS (win+v).
//
//	clip          — само меню (в окне, которое держит служба magicos-clip)
//	clip --toggle — win+v: показать, спрятать или перенести окно меню
//
// Историю пишет cliphist (служба magicos-clipboard), clip её показывает:
// Enter кладёт запись обратно в буфер. Окно — то же окно-меню, что у
// launch (internal/menuwin).
package main

import (
	"fmt"
	"os"

	tea "charm.land/bubbletea/v2"

	"magicos/internal/menuwin"
	"magicos/internal/theme"
)

// menu — окно clip: служба, которая его держит, и его app_id в sway.
var menu = menuwin.Window{Unit: "magicos-clip.service", AppID: "magicos-clip"}

func main() {
	if len(os.Args) > 1 && os.Args[1] == "--toggle" {
		if err := menu.Toggle(true); err != nil {
			fmt.Fprintln(os.Stderr, "clip: "+err.Error())
			os.Exit(1)
		}
		return
	}
	st, err := loadState()
	if _, err := tea.NewProgram(newModel(st, err)).Run(); err != nil {
		fmt.Fprintln(os.Stderr, theme.New(true).Error.Render("clip: "+err.Error()))
		os.Exit(1)
	}
}
