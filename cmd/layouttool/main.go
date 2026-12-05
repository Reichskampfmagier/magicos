// layouttool — строчная утилита MagicOS для раскладок клавиатуры.
// Раскладки ведёт sway: утилита показывает и меняет их командами sway,
// а список сохраняет в файл, который sway подключает при входе.
package main

import (
	"fmt"
	"os"

	tea "charm.land/bubbletea/v2"

	"magicos/internal/layouts"
	"magicos/internal/theme"
)

func main() {
	cat, err := layouts.LoadCatalog()
	if err != nil {
		fail(err)
	}
	if len(os.Args) > 1 && os.Args[1] == "--indicator" {
		indicatorMain()
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "--menu-data" {
		if err := printMenuData(cat); err != nil {
			fail(err)
		}
		return
	}
	ls, k, err := current(cat)
	if err != nil {
		fail(err)
	}
	events, _ := subscribe("input") // не вышло — просто без слежения за win+space
	// Без alt-screen: окно рисуется прямо под командой.
	if _, err := tea.NewProgram(newModel(cat, ls, k, loadFlag(RadialFile), loadFlag(InfieldFile), events)).Run(); err != nil {
		fail(err)
	}
}

// layout — раскладка (общая с установщиком, internal/layouts).
type layout = layouts.Layout

func fail(err error) {
	fmt.Fprintln(os.Stderr, theme.New(true).Error.Render("layouttool: "+err.Error()))
	os.Exit(1)
}

// current — раскладки сейчас: из своего файла, если он про то же, что
// включено в sway (там точнее: с вариантами), иначе — как у sway.
func current(cat []layout) ([]layout, swayKeyboard, error) {
	k, err := readSway()
	if err != nil {
		return nil, k, err
	}
	ls, ok, err := loadLayouts(cat)
	if err != nil {
		return nil, k, err
	}
	if !ok || !same(ls, k.Names) {
		ls = fromSway(cat, k.Names) // файла ещё нет или sway настроен иначе
	}
	return ls, k, nil
}

// same — тот же ли список, что у sway (sway знает только полные имена).
func same(ls []layout, names []string) bool {
	if len(ls) != len(names) {
		return false
	}
	for i, l := range ls {
		if l.Desc != names[i] {
			return false
		}
	}
	return true
}
