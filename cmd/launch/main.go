// launch — меню запуска приложений MagicOS (win+d).
//
//	launch                — сам лаунчер (в окне, которое открывает --toggle)
//	launch --toggle       — показать или спрятать окно лаунчера (win+d)
//	launch --start-hidden — запустить окно скрытым (служба magicos-launch)
//	launch --list         — какие приложения видит лаунчер
package main

import (
	"fmt"
	"os"
	"os/exec"
	"syscall"

	tea "charm.land/bubbletea/v2"

	"magicos/internal/theme"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "--list" { // что видит лаунчер: проверка списка
		for _, a := range loadApps(systemEnv()) {
			fmt.Printf("%-40s %-30s %q\n", a.ID, a.Name, a.Exec)
		}
		return
	}
	if len(os.Args) > 1 && (os.Args[1] == "--toggle" || os.Args[1] == "--start-hidden") {
		runWindow(os.Args[1] == "--start-hidden")
		return
	}
	st, err := loadState()
	if _, err := tea.NewProgram(newModel(loadApps(systemEnv()), st, err)).Run(); err != nil {
		fail(err)
	}
}

// runWindow запускает kitten с окном лаунчера на месте этой программы.
func runWindow(hidden bool) {
	self, err := os.Executable()
	if err != nil {
		fail(err)
	}
	kitten, err := exec.LookPath("kitten")
	if err != nil {
		fail(err)
	}
	fail(syscall.Exec(kitten, kittenArgs(confFiles(), os.Getenv("XDG_RUNTIME_DIR"), self, hidden), os.Environ()))
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, theme.New(true).Error.Render("launch: "+err.Error()))
	os.Exit(1)
}
