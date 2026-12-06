// screenspy — строчная утилита MagicOS: скриншоты, запись экрана и
// мгновенный повтор. Без аргументов — окно (строчное, прямо под командой):
// сводка, вкладки screenshots, recording, instant replay и их настройки.
// Команды — их вызывают клавиши sway, службы systemd и само окно:
//
//	screenspy shot area|edit|full      — скриншот: зона в файл и буфер (Print), зона в
//	                                     редактор (ctrl+Print), весь экран (shift+Print)
//	screenspy keys                     — клавиши действий (* — переназначенная)
//	screenspy keys set <действие> <сочетание> — переназначить (area, edit, full, record, save)
//	screenspy keys reset <действие>    — вернуть клавишу по умолчанию
//	screenspy replay on|off <монитор>  — включить или выключить повтор монитора
//	screenspy save                     — сохранить повтор всех мониторов (win+Print)
//	screenspy record toggle            — запись монитора с фокусом: начать или остановить (win+ctrl+Print)
//	screenspy record toggle-all        — запись всех мониторов (win+shift+Print)
//	screenspy clean                    — автоочистка: старые файлы в корзину (таймер раз в день)
//	screenspy run replay|record <монитор> — сам повтор или запись: запускают службы
//	                                     magicos-replay@ и magicos-record@
//	screenspy saved <файл> <тип>       — после сохранения: вызывает gpu-screen-recorder (-sc)
//
// Что включено, живёт в systemd (службы magicos-replay@ и magicos-record@), параметры —
// в ~/.config/magicos/screenspy.json (internal/screenspy).
package main

import (
	"errors"
	"fmt"
	"os"

	tea "charm.land/bubbletea/v2"

	"magicos/internal/theme"
)

const usage = `usage:
  screenspy shot area|edit|full
  screenspy keys [set <action> <combo> | reset <action>]
  screenspy replay on|off <monitor>
  screenspy save
  screenspy record toggle|toggle-all
  screenspy clean
  screenspy run replay|record <monitor>
  screenspy saved <file> <type>`

func main() {
	if len(os.Args) == 1 {
		// Без alt-screen: блок рисуется прямо под командой.
		if _, err := tea.NewProgram(newModel(newSystem())).Run(); err != nil {
			fail(err)
		}
		return
	}
	if err := run(os.Args[1:]); err != nil {
		fail(err)
	}
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, theme.New(true).Error.Render("screenspy: "+err.Error()))
	os.Exit(1)
}

var errUsage = errors.New(usage)

func run(args []string) error {
	switch {
	case len(args) == 1 && args[0] == "keys":
		return keysList()
	case len(args) == 4 && args[0] == "keys" && args[1] == "set":
		return keySet(args[2], args[3])
	case len(args) == 3 && args[0] == "keys" && args[1] == "reset":
		return keySet(args[2], "")
	case len(args) == 2 && args[0] == "shot":
		return shot(args[1])
	case len(args) == 3 && args[0] == "replay" && (args[1] == "on" || args[1] == "off"):
		return replaySwitch(args[2], args[1] == "on")
	case len(args) == 1 && args[0] == "save":
		return save()
	case len(args) == 2 && args[0] == "record" && (args[1] == "toggle" || args[1] == "toggle-all"):
		return recordToggle(args[1] == "toggle-all")
	case len(args) == 1 && args[0] == "clean":
		return clean()
	case len(args) == 3 && args[0] == "run" && args[1] == "replay":
		return runReplay(args[2])
	case len(args) == 3 && args[0] == "run" && args[1] == "record":
		return runRecord(args[2])
	case len(args) == 3 && args[0] == "saved":
		return saved(args[1], args[2])
	}
	return errUsage
}
