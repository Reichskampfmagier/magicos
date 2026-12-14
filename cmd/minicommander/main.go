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
	m := newModel(theme.New(), dir, os.Args[1])
	// Мышь: окно начнётся на строке курсора — спросить терминал до
	// запуска Bubble Tea (потом ответ достался бы ему).
	if row, h, ok := theme.CursorRow(); ok {
		m.frame = theme.NewInlineFrame(row, h)
	}
	// tea.NewProgram копирует модель по значению: send надо ставить
	// замыканием-переходником, иначе внутри программы он останется nil
	// и inotify-события до модели не дойдут.
	// release/restore — тот же приём-переходник: программа создаётся
	// позже, а поля модели копируются по значению.
	var sendFn func(tea.Msg)
	var releaseFn, restoreFn func() error
	m.send = func(msg tea.Msg) {
		if sendFn != nil {
			sendFn(msg)
		}
	}
	m.release = func() error {
		if releaseFn != nil {
			return releaseFn()
		}
		return nil
	}
	m.restore = func() error {
		if restoreFn != nil {
			return restoreFn()
		}
		return nil
	}
	p := tea.NewProgram(m)
	sendFn = p.Send // inotify-горутина шлёт события через программу
	releaseFn, restoreFn = p.ReleaseTerminal, p.RestoreTerminal
	// Строчная — без alt-screen: блок рисуется прямо под командой.
	final, err := p.Run()
	if fm, ok := final.(model); ok {
		fm.stopWatch()
	}
	if err != nil {
		fail(err)
	}
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, theme.New().Error.Render("minicommander: "+err.Error()))
	os.Exit(1)
}
