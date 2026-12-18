// arkancrypt — зашифрованный архив MagicOS: LUKS2 в файле, всё через
// udisks2. Пока архив закрыт, данных нет совсем; пока открыт — это
// обычная папка (~/Depot и данные приложений).
package main

import (
	"fmt"
	"os"
	"os/exec"

	"golang.org/x/sys/unix"

	"magicos/internal/theme"
)

const usageText = `usage: arkancrypt [--window | --toggle | create | status --json | panic | backup | restore <file> | watch]`

func main() {
	// Без дампа памяти при падении; другие программы пользователя не могут
	// подключиться к процессу отладчиком и прочитать пароль из памяти.
	unix.Prctl(unix.PR_SET_DUMPABLE, 0, 0, 0, 0)

	args := os.Args[1:]
	cmd := ""
	if len(args) > 0 {
		cmd = args[0]
	}
	switch cmd {
	case "":
		runWindow(defaultPaths(), false)
	case "--window":
		runWindow(defaultPaths(), true)
	case "--toggle":
		if err := toggle(); err != nil {
			fail(err)
		}
	case "create":
		runCreate(defaultPaths())
	case "panic":
		runPanic(defaultPaths())
	case "status":
		runStatus(defaultPaths(), args[1:])
	case "backup":
		runBackup(defaultPaths())
	case "restore":
		runRestore(defaultPaths(), args[1:])
	case "watch":
		runWatch(defaultPaths())
	default:
		fmt.Fprintln(os.Stderr, usageText)
		os.Exit(2)
	}
}

// WindowUnit — служба окна arkancrypt (win+shift+a): окно всегда одно.
const WindowUnit = "magicos-arkancrypt.service"

// toggle — окно открыто — закрыть (остановить его службу), нет — открыть.
func toggle() error {
	if exec.Command("systemctl", "--user", "is-active", "--quiet", WindowUnit).Run() == nil {
		return exec.Command("systemctl", "--user", "stop", WindowUnit).Run()
	}
	exec.Command("systemctl", "--user", "reset-failed", WindowUnit).Run() // после неудачных запусков
	return exec.Command("systemctl", "--user", "start", WindowUnit).Run()
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, theme.New().Error.Render("arkancrypt: "+err.Error()))
	os.Exit(1)
}
