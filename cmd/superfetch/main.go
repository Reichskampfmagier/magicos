// superfetch — утилита MagicOS для системной сводки: что за машина и что
// за система. Строчная форма: блок рисуется прямо под командой, без
// alt-screen, с отступом theme.BottomGap.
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
	// Одиночный -md пакет flag не принимает (нужен аргумент), поэтому
	// токен вырезается до парсинга: без значения — случайная сборка.
	args, random := stripBareMD(os.Args[1:])
	if err := flag.CommandLine.Parse(args); err != nil {
		fail(err)
	}
	var mini MiniConfig
	if random {
		mini = randomMini()
	} else if err := parseMD(*md, &mini); err != nil {
		fail(err)
	}
	// Без alt-screen: сводка рисуется прямо под командой.
	if _, err := tea.NewProgram(newModel(mini, *md != "" || random)).Run(); err != nil {
		fail(err)
	}
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, theme.New(true).Error.Render("superfetch: "+err.Error()))
	os.Exit(1)
}
