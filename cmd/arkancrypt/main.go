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
	// Под sudo всё было бы чужим: архив и настройки root, а не пользователя.
	if os.Geteuid() == 0 {
		fail(plain("run it without sudo"))
	}
	p, err := defaultPaths()
	if err != nil {
		fail(err)
	}
	if cmd != "restore" { // там в аргументах путь — от текущей папки
		leaveDir()
	}
	switch cmd {
	case "":
		runWindow(p, false)
	case "--window":
		runWindow(p, true)
	case "--toggle":
		if err := toggle(p); err != nil {
			failLoud(err)
		}
	case "create":
		runCreate(p)
	case "panic":
		runPanic(p)
	case "status":
		runStatus(p, args[1:])
	case "backup":
		runBackup(p)
	case "restore":
		runRestore(p, args[1:])
	case "watch":
		runWatch(p)
	default:
		usage()
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, usageText)
	os.Exit(2)
}

// leaveDir — уйти из текущей папки: запущенный из папки внутри архива
// arkancrypt сам не давал бы его закрыть.
func leaveDir() { os.Chdir("/") }

// WindowUnit — служба окна arkancrypt (win+shift+a): окно всегда одно.
const WindowUnit = "magicos-arkancrypt.service"

// toggle — окна нет — открыть; есть — закрыть. Закрывается оно само (tell):
// посреди работы остаётся на экране. Не отвечает — останавливает служба.
func toggle(p paths) error {
	if tell(p, "toggle\n") {
		return nil
	}
	if systemctl("is-active", "--quiet", WindowUnit) == nil {
		return systemctl("stop", "--no-block", WindowUnit)
	}
	systemctl("reset-failed", WindowUnit) // после неудачных запусков
	if systemctl("start", WindowUnit) != nil {
		return plain("window did not start")
	}
	return nil
}

// fail — ошибка в терминал или в журнал (туда — без цвета) и выход.
func fail(err error) {
	text := "arkancrypt: " + explain(err)
	if isTerm(os.Stderr) {
		text = theme.New().Error.Render(text)
	}
	fmt.Fprintln(os.Stderr, text)
	os.Exit(1)
}

// failLoud — то же, но для команд, которые запускает клавиша sway: терминала
// у них нет, ошибку никто бы не увидел.
func failLoud(err error) {
	if !isTerm(os.Stderr) {
		notify(explain(err))
	}
	fail(err)
}

func isTerm(f *os.File) bool {
	_, err := unix.IoctlGetTermios(int(f.Fd()), unix.TCGETS)
	return err == nil
}
