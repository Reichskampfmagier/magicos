// clock — часы MagicOS: время, таймеры, будильник, календарь, секундомер.
// Полноэкранная утилита. Таймеры живут в службе clockd, окно их только рисует.
// Окно открывает win+w или служба clockd, когда что-то сработало: в обоих
// случаях через systemd (magicos-clock.service), поэтому окно всегда одно.
// clock --place — встать на своё место на экране (place.go); clock --toggle —
// win+w: открыть, спрятать, достать или перенести окно на этот стол;
// clock --show — то же, но не прятать: так зовёт служба (toggle.go).
package main

import (
	"fmt"
	"os"

	tea "charm.land/bubbletea/v2"

	"magicos/internal/theme"
)

func main() {
	m := newModel()
	switch {
	case len(os.Args) == 2 && os.Args[1] == "--place":
		m.place = true
	case len(os.Args) == 2 && (os.Args[1] == "--toggle" || os.Args[1] == "--show"):
		if err := toggle(os.Args[1] == "--toggle"); err != nil {
			fmt.Fprintln(os.Stderr, "clock:", err)
			os.Exit(1)
		}
		return
	case len(os.Args) > 1:
		fmt.Fprintln(os.Stderr, "usage: clock [--place | --toggle | --show]")
		os.Exit(2)
	}
	_, err := tea.NewProgram(m).Run()
	fmt.Print(deleteImages()) // картинки не должны пережить окно
	if err != nil {
		fmt.Fprintln(os.Stderr, theme.New(true).Error.Render("clock: "+err.Error()))
		os.Exit(1)
	}
}
