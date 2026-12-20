// lagezentrum — база знаний MagicOS: дерево заметок слева, редактор
// (встроенный Neovim) в центре. Полноэкранная утилита для kitty, команда
// запуска — lage. План — docs/specs/lagezentrum.md; сейчас — этап 1.1,
// шаг 2: Neovim внутри, на тестовой заметке во временной папке.
package main

import (
	"fmt"
	"os"
	"path/filepath"

	tea "charm.land/bubbletea/v2"

	"magicos/internal/theme"
)

// TestFile — тестовая заметка шага 1.1.2. Живёт во временной папке и
// исчезает при выходе; архив arkancrypt — этап 1.2.
const TestFile = "test.md"

const testNote = `# Lagezentrum

Тестовая заметка: её можно править, она лежит во временной папке и исчезнет при выходе.

## Что проверить

- текст набирается, курсор меняет форму: блок в normal, черта в insert;
- режим и позиция курсора — в нижней линии рамки;
- широкие знаки не сдвигают строку: 日本語 😀 — и после них текст ровно;
- окно сужается — строки переносятся;
- у этой строки метка на полях, а подсветка едет вместе с текстом, когда выше вставляют строки.

Длинная строка переносится по ширине панели мягко, по словам, а не обрезается на краю: чем уже окно, тем больше в ней строк на экране, но в файле это одна строка.
`

func main() {
	if len(os.Args) > 1 {
		fmt.Fprintln(os.Stderr, "usage: lage")
		os.Exit(2)
	}
	dir, err := testDir()
	if err != nil {
		fail(err)
	}
	defer os.RemoveAll(dir)

	m := newModel(loadSettings())
	ed := newEditor()
	m.ed, m.dir, m.file = ed, dir, TestFile
	p := tea.NewProgram(m)
	ed.send = p.Send
	final, err := p.Run()

	if fm, ok := final.(model); ok {
		ed = fm.ed   // после перезапуска Neovim — уже другой
		if fm.drag { // вышли, не отпустив границу: ширина всё равно запоминается
			if err := fm.set.save(); err != nil {
				fmt.Fprintln(os.Stderr, theme.New().Error.Render("lagezentrum: settings: "+err.Error()))
			}
		}
	}
	ed.stop()
	if err != nil {
		os.RemoveAll(dir)
		fail(err)
	}
}

// testDir — временная папка с тестовой заметкой, в $XDG_RUNTIME_DIR (в
// памяти, только у этого пользователя).
func testDir() (string, error) {
	dir, err := os.MkdirTemp(os.Getenv("XDG_RUNTIME_DIR"), "lagezentrum-test-")
	if err != nil {
		return "", err
	}
	if err := os.WriteFile(filepath.Join(dir, TestFile), []byte(testNote), 0o600); err != nil {
		os.RemoveAll(dir)
		return "", err
	}
	return dir, nil
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, theme.New().Error.Render("lagezentrum: "+err.Error()))
	os.Exit(1)
}
