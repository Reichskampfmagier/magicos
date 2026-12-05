// install — установщик MagicOS. Полноэкранный: на живом образе его
// открывает kitty на весь экран (cage). Сверху логотип, посередине то, что
// настраивает каждый (сеть, пользователь, диск), внизу — install; Tab —
// дополнительные настройки. Ставит систему archinstall, тихо, по файлам,
// которые готовит установщик (этап 9).
//
//	install            — меню установки;
//	install --dry-run  — то же, но без установки: на рабочей машине.
package main

import (
	"fmt"
	"os"

	tea "charm.land/bubbletea/v2"

	"magicos/internal/theme"
)

func main() {
	dry := false
	switch {
	case len(os.Args) == 1:
	case len(os.Args) == 2 && os.Args[1] == "--dry-run":
		dry = true
	default:
		fmt.Fprintln(os.Stderr, "usage: install [--dry-run]")
		os.Exit(2)
	}
	m := newModel()
	m.dry = dry
	if _, err := tea.NewProgram(m).Run(); err != nil {
		fmt.Fprintln(os.Stderr, theme.New(true).Error.Render("install: "+err.Error()))
		os.Exit(1)
	}
}
