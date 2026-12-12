// minicommander — мозг строчного проводника ex: показывает список текущей
// папки; на Enter пишет абсолютный путь папки в файл из argv[1] и выходит.
// Переход в папку делает шелл-функция ex (dist/bash/ex.bash): программа не
// может поменять каталог родительского шелла — для этого нужен временный
// файл между ними (тот же трюк, что у yazi, lf и broot).
package main

import (
	"fmt"
	"os"

	tea "charm.land/bubbletea/v2"

	"magicos/internal/theme"
)

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: minicommander <result-file>")
		os.Exit(2)
	}
	dir, err := os.Getwd()
	if err != nil {
		fail(err)
	}
	m := newModel(theme.New(true), dir, os.Args[1])
	// Строчная — без alt-screen: блок рисуется прямо под командой.
	if _, err := tea.NewProgram(m).Run(); err != nil {
		fail(err)
	}
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, theme.New(true).Error.Render("minicommander: "+err.Error()))
	os.Exit(1)
}
