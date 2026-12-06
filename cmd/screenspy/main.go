// screenspy — строчная утилита MagicOS: скриншоты, запись экрана и
// мгновенный повтор. Окно появится позже; пока — команды, которые вызывают
// клавиши sway и службы systemd:
//
//	screenspy replay on|off <монитор>  — включить или выключить повтор монитора
//	screenspy save                     — сохранить повтор всех мониторов (win+Print)
//	screenspy run replay <монитор>     — сам повтор: запускает служба magicos-replay@
//	screenspy saved <файл> <тип>       — после сохранения: вызывает gpu-screen-recorder (-sc)
//
// Что включено, живёт в systemd (службы magicos-replay@<монитор>), параметры —
// в ~/.config/magicos/screenspy.json (internal/screenspy).
package main

import (
	"errors"
	"fmt"
	"os"

	"magicos/internal/theme"
)

const usage = `usage:
  screenspy replay on|off <monitor>
  screenspy save
  screenspy run replay <monitor>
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
	case len(args) == 3 && args[0] == "replay" && (args[1] == "on" || args[1] == "off"):
		return replaySwitch(args[2], args[1] == "on")
	case len(args) == 1 && args[0] == "save":
		return save()
	case len(args) == 3 && args[0] == "run" && args[1] == "replay":
		return runReplay(args[2])
	case len(args) == 3 && args[0] == "saved":
		return saved(args[1], args[2])
	}
	return errUsage
}
