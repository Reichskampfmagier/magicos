// lagezentrum — база знаний MagicOS: дерево заметок слева, редактор
// (встроенный Neovim) в центре. Полноэкранная утилита для kitty, команда
// запуска — lage. План — docs/specs/lagezentrum.md; сейчас — этап 1.1,
// шаг 1: каркас окна с заглушками.
package main

import (
	"fmt"
	"os"

	tea "charm.land/bubbletea/v2"

	"magicos/internal/theme"
)

func main() {
	if len(os.Args) > 1 {
		fmt.Fprintln(os.Stderr, "usage: lage")
		os.Exit(2)
	}
	final, err := tea.NewProgram(newModel(loadSettings())).Run()
	if m, ok := final.(model); ok && m.drag {
		// Вышли, не отпустив границу: ширина всё равно запоминается.
		if err := m.set.save(); err != nil {
			fmt.Fprintln(os.Stderr, theme.New().Error.Render("lagezentrum: settings: "+err.Error()))
		}
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, theme.New().Error.Render("lagezentrum: "+err.Error()))
		os.Exit(1)
	}
}
