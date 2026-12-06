// screenspy — строчная утилита MagicOS: скриншоты, запись экрана и
// мгновенный повтор. Окно появится позже; пока — команды, которые вызывают
// клавиши sway и службы systemd:
//
//	screenspy shot area|edit|full      — скриншот: зона в файл и буфер (Print), зона в
//	                                     редактор (ctrl+Print), весь экран (shift+Print)
//	screenspy keys                     — клавиши действий (* — переназначенная)
//	screenspy keys set <действие> <сочетание> — переназначить (area, edit, full, record, save)
//	screenspy keys reset <действие>    — вернуть клавишу по умолчанию
//	screenspy replay on|off <монитор>  — включить или выключить повтор монитора
//	screenspy save                     — сохранить повтор всех мониторов (win+Print)
//	screenspy record toggle            — начать или остановить запись (ctrl+shift+Print)
//	screenspy record start|stop <монитор>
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

	"magicos/internal/theme"
)

const usage = `usage:
  screenspy shot area|edit|full
  screenspy keys [set <action> <combo> | reset <action>]
  screenspy replay on|off <monitor>
  screenspy save
  screenspy record toggle
  screenspy record start|stop <monitor>
  screenspy run replay|record <monitor>
  screenspy saved <file> <type>`

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, theme.New(true).Error.Render("screenspy: "+err.Error()))
		os.Exit(1)
	}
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
	case len(args) == 2 && args[0] == "record" && args[1] == "toggle":
		return recordToggle()
	case len(args) == 3 && args[0] == "record" && args[1] == "start":
		return recordStart(args[2])
	case len(args) == 3 && args[0] == "record" && args[1] == "stop":
		return recordStop(args[2])
	case len(args) == 3 && args[0] == "run" && args[1] == "replay":
		return runReplay(args[2])
	case len(args) == 3 && args[0] == "run" && args[1] == "record":
		return runRecord(args[2])
	case len(args) == 3 && args[0] == "saved":
		return saved(args[1], args[2])
	}
	return errUsage
}
