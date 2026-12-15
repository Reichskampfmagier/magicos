// arkancrypt — зашифрованный архив MagicOS: LUKS2 в файле, всё через
// udisks2. Пока архив закрыт, данных нет совсем; пока открыт — это
// обычная папка (~/Depot и данные приложений).
package main

import (
	"fmt"
	"os"

	"golang.org/x/sys/unix"

	"magicos/internal/theme"
)

const usageText = `usage: arkancrypt [create]`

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
		runWindow(defaultPaths())
	case "create":
		runCreate(defaultPaths())
	default:
		fmt.Fprintln(os.Stderr, usageText)
		os.Exit(2)
	}
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, theme.New().Error.Render("arkancrypt: "+err.Error()))
	os.Exit(1)
}
