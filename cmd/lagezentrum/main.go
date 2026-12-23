// lagezentrum — база знаний MagicOS: дерево заметок слева, редактор
// (встроенный Neovim) в центре. Полноэкранная утилита для kitty, команда
// запуска — lage. План — docs/specs/lagezentrum.md; сейчас — этап 1.2:
// база в архиве arkancrypt.
package main

import (
	"fmt"
	"os"

	tea "charm.land/bubbletea/v2"

	"magicos/internal/theme"
)

// TestFile — заметка с пробными метками (marks.go).
const TestFile = "test.md"

// MaxFPS — частота кадров: наибольшая, какую позволяет Bubble Tea.
const MaxFPS = 120

func main() {
	if len(os.Args) > 1 {
		fmt.Fprintln(os.Stderr, "usage: lage")
		os.Exit(2)
	}
	cwd, err := workDir()
	if err != nil {
		fail(err)
	}
	// Своя рабочая папка — тоже вне архива: запустили lage из базы —
	// архив всё равно не занят.
	if err := os.Chdir(cwd); err != nil {
		fail(err)
	}

	m := newModel(loadSettings())
	m.envBase, m.cwd, m.out = os.Getenv(BaseEnv), cwd, &sender{}
	m.mounts = openMounts()
	// Кадр выводится на экран по таймеру Bubble Tea: при 120 кадрах в
	// секунду знак ждёт его вдвое меньше, чем при обычных 60
	// (latency_test.go, замер — в отчёте шага 1.1.8).
	p := tea.NewProgram(m, tea.WithFPS(MaxFPS))
	m.out.send = p.Send
	final, err := p.Run()

	if fm, ok := final.(model); ok {
		if fm.drag { // вышли, не отпустив границу: ширина всё равно запоминается
			if err := fm.set.save(); err != nil {
				fmt.Fprintln(os.Stderr, theme.New().Error.Render("lagezentrum: settings: "+err.Error()))
			}
		}
		fmt.Print(fm.logoPics.Forget(), fm.sortPics.Forget(), fm.markPics.Forget(), fm.headPics.pics.Forget(), fm.dropPic.forget()) // картинки больше не нужны терминалу
		if cmd := fm.saveTree(); cmd != nil {                                                                                       // раскрытые папки и курсор — в базу
			if msg, _ := cmd().(treeSavedMsg); msg.err != nil {
				fmt.Fprintln(os.Stderr, theme.New().Error.Render("lagezentrum: tree: "+msg.err.Error()))
			}
		}
		fm.watch.Close()
		if fm.ed != nil {
			fm.ed.save() // до остановки: запросы выполняются по очереди
			fm.ed.stop()
		}
	}
	if err != nil {
		fail(err)
	}
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, theme.New().Error.Render("lagezentrum: "+err.Error()))
	os.Exit(1)
}
