// intrusive — строчная утилита MagicOS: настройки трёх навязчивых помощников.
//
//   - eye-saver — перерывы: пора отдохнуть — рамка вокруг экрана, убрать её
//     можно только перерывом.
//   - sleep-saver — пора спать.
//   - neugier-guard — охрана: ПК оставили, а потом за него сели — отсчёт,
//     за который нужно ввести пароль, иначе сессия завершается.
//
// Настройки — в ~/.config/magicos/intrusive.json. eye-saver и sleep-saver
// работают в графическом слое (quickshell, EyeSaver.qml и SleepSaver.qml):
// читают их оттуда и пишут своё состояние в $XDG_RUNTIME_DIR. Forced
// powermenu у sleep-saver — powermenu --forced. neugier-guard — тоже там
// (NeugierGuard.qml). Флаг -demo добавляет упавшую службу
// и требуемые действия, чтобы посмотреть, как это выглядит.
package main

import (
	"flag"
	"fmt"
	"os"

	tea "charm.land/bubbletea/v2"

	"magicos/internal/theme"
)

func main() {
	demo := flag.Bool("demo", false, "show a failing service and pending actions")
	flag.Parse()
	b, err := newFiles(*demo)
	if err != nil {
		fail(err)
	}
	// Без alt-screen: блок рисуется прямо под командой.
	if _, err := tea.NewProgram(newModel(b)).Run(); err != nil {
		fail(err)
	}
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, theme.New(true).Error.Render("intrusive: "+err.Error()))
	os.Exit(1)
}
