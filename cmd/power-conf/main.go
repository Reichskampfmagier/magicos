// power-conf — помощник powermenu с правами root. Только автосон:
//
//	power-conf autosleep off|once|always  — через pkexec (polkit:
//	                                        org.magicos.power.autosleep)
//	power-conf autosleep-watch always|once — сторож: службы magicos-autosleep
//	                                        и magicos-autosleep-once
//
// Положение автосна — это состояние служб в systemd (internal/power/
// autosleep.go): помощник их включает и выключает, сторож усыпляет
// компьютер, когда в системе никого нет. Обновление и сами действия
// запускает systemd.
package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"

	"magicos/internal/power"
)

func main() {
	args := os.Args[1:]
	var err error
	switch {
	case len(args) == 2 && args[0] == "autosleep":
		var s power.Autosleep
		if s, err = parseAutosleep(args[1]); err == nil {
			err = setAutosleep(s)
		}
	case len(args) == 2 && args[0] == "autosleep-watch" && (args[1] == "always" || args[1] == "once"):
		err = watch(args[1] == "once")
	default:
		err = fmt.Errorf("usage: power-conf autosleep off|once|always")
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "power-conf: "+err.Error())
		os.Exit(1)
	}
}

func parseAutosleep(s string) (power.Autosleep, error) {
	for _, a := range []power.Autosleep{power.AutosleepOff, power.AutosleepOnce, power.AutosleepAlways} {
		if a.Name() == s {
			return a, nil
		}
	}
	return 0, fmt.Errorf("unknown autosleep mode %q", s)
}

// unitCommands — какие команды systemctl приводят службы к положению s.
// «Только в этот раз» отменяет «всегда»: так его и выбирают — на один выход.
func unitCommands(s power.Autosleep) [][]string {
	always := []string{"disable", "--now", power.AutosleepUnit}
	once := []string{"stop", "--no-block", power.AutosleepOnceUnit}
	switch s {
	case power.AutosleepAlways:
		always = []string{"enable", "--now", power.AutosleepUnit}
	case power.AutosleepOnce:
		once = []string{"start", "--no-block", power.AutosleepOnceUnit}
	}
	return [][]string{always, once}
}

// setAutosleep — службы в положении s, старая настройка logind убрана.
func setAutosleep(s power.Autosleep) error {
	if err := removeLegacy("/"); err != nil {
		return err
	}
	for _, args := range unitCommands(s) {
		if err := systemctl(args...); err != nil {
			return err
		}
	}
	return nil
}

// removeLegacy убирает файлы настройки logind, которыми автосон был
// устроен раньше, и просит logind перечитать настройки, если что-то
// убрал. root — корень файловой системы ("/" или каталог в тестах).
func removeLegacy(root string) error {
	removed := false
	for _, p := range power.LegacyAutosleepConf {
		err := os.Remove(filepath.Join(root, p))
		switch {
		case err == nil:
			removed = true
		case !errors.Is(err, os.ErrNotExist):
			return err
		}
	}
	if removed && root == "/" {
		return systemctl("reload", "systemd-logind.service")
	}
	return nil
}

func systemctl(args ...string) error {
	out, err := exec.Command("/usr/bin/systemctl", args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("systemctl %v: %v: %s", args, err, out)
	}
	return nil
}
