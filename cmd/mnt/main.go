// mnt — строчная утилита MagicOS для дисков и разделов.
// Монтирование и извлечение — с вопросом у строки, Enter подтверждает.
package main

import (
	"fmt"
	"os"

	tea "charm.land/bubbletea/v2"

	"magicos/internal/theme"
)

func main() {
	devs, err := loadDevices()
	if err != nil {
		fail(err)
	}
	// Без alt-screen: меню рисуется прямо под командой.
	if _, err := tea.NewProgram(newModel(devs)).Run(); err != nil {
		fail(err)
	}
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, theme.New(true).Error.Render("mnt: "+err.Error()))
	os.Exit(1)
}
