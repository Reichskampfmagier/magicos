// superfetch — утилита MagicOS для системной сводки: что за машина и что
// за система.
//
//	superfetch           — строчная: блок прямо под командой, без
//	                       alt-screen, с отступом theme.BottomGap;
//	superfetch --window  — то же в своём плавающем окне с рамкой (его
//	                       запускает служба magicos-superfetch, sway ставит
//	                       его в центр);
//	superfetch --toggle  — окна нет — открыть, есть — закрыть.
//
// -md — конфигурация миниатюры (на обеих формах).
package main

import (
	"flag"
	"fmt"
	"os"

	tea "charm.land/bubbletea/v2"

	"magicos/internal/theme"
)

func main() {
	md := flag.String("md", "", "miniature config: sockets-slots-sticks, one digit per parameter; without a value — random build")
	window := flag.Bool("window", false, "show in its own framed window (started by the magicos-superfetch service)")
	toggleWin := flag.Bool("toggle", false, "open the window if it is closed, close it if it is open")
	// Одиночный -md пакет flag не принимает (нужен аргумент), поэтому
	// токен вырезается до парсинга: без значения — случайная сборка.
	args, random := stripBareMD(os.Args[1:])
	if err := flag.CommandLine.Parse(args); err != nil {
		fail(err)
	}
	if *toggleWin {
		if err := toggle(); err != nil {
			fail(err)
		}
		return
	}
	var mini MiniConfig
	if random {
		mini = randomMini()
	} else if err := parseMD(*md, &mini); err != nil {
		fail(err)
	}
	// Строчная — без alt-screen: сводка рисуется прямо под командой;
	// окно — во весь терминал своего kitty (View: AltScreen).
	m := newModel(mini, *md != "" || random)
	m.window = *window
	if _, err := tea.NewProgram(m).Run(); err != nil {
		fail(err)
	}
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, theme.New(true).Error.Render("superfetch: "+err.Error()))
	os.Exit(1)
}
