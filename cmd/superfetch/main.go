// superfetch — утилита MagicOS для системной сводки: что за машина и что
// за система. Строчная форма: блок рисуется прямо под командой, без
// alt-screen, с отступом theme.BottomGap.
package main

import (
	"fmt"
	"os"

	tea "charm.land/bubbletea/v2"

	"magicos/internal/theme"
)

func main() {
	// Без alt-screen: сводка рисуется прямо под командой.
	if _, err := tea.NewProgram(newModel()).Run(); err != nil {
		fail(err)
	}
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, theme.New(true).Error.Render("superfetch: "+err.Error()))
	os.Exit(1)
}
