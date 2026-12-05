// install — установщик MagicOS. Полноэкранный: на живом образе его
// открывает kitty на весь экран (cage). Сверху логотип, посередине то, что
// настраивает каждый (сеть, раскладки, имя, пользователь, диск), внизу —
// install. Ставит систему archinstall, тихо, по файлам, которые готовит
// установщик (config.go, install.go). На образе — команда magicos-installer
// (iso/build.sh).
//
//	install            — меню установки;
//	install --dry-run  — то же, но без установки: на рабочей машине.
package main

import (
	"fmt"
	"os"

	tea "charm.land/bubbletea/v2"

	"magicos/internal/theme"
	"magicos/internal/wifi"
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
	// Wi-Fi — мини-версия утилиты wifi внутри меню. Нет iwd — пункт network
	// всё равно работает по проводу, а справа — почему Wi-Fi нет.
	if w, err := wifi.New(wifi.Options{Mini: true, Embedded: true}); err != nil {
		m.wifiErr = err.Error()
	} else {
		m.wifi, m.wifiOK = w, true
	}
	if _, err := tea.NewProgram(m).Run(); err != nil {
		fmt.Fprintln(os.Stderr, theme.New(true).Error.Render("install: "+err.Error()))
		os.Exit(1)
	}
}
