// aliastool — строчная утилита MagicOS для алиасов шелла входа. Показывает
// алиасы из rc-файла (~/.bashrc или ~/.zshrc): F или Enter правит команду
// выбранного алиаса, a добавляет новый (имя + команда), x убирает с
// подтверждением. Свои алиасы утилита держит в блоке-маркерах rc-файла;
// чужие строки остаются как есть.
//
// aliastool --ensure — тихо, без окна: первая строка блока подключает оболочку
// MagicOS (/usr/share/magicos/shellrc). Запускается при каждом входе в сеанс;
// строка уже есть — файл не трогается.
package main

import (
	"fmt"
	"os"

	tea "charm.land/bubbletea/v2"

	"magicos/internal/theme"
)

func main() {
	ensure := len(os.Args) > 1 && os.Args[1] == "--ensure"
	path, err := storePath()
	if err != nil {
		if ensure {
			return // шелл не bash и не zsh — подключать некуда, это не ошибка
		}
		fail(err)
	}
	s, err := loadStore(path)
	if err != nil {
		fail(err)
	}
	if ensure {
		if s.ensureHook() {
			if err := s.save(); err != nil {
				fail(err)
			}
		}
		return
	}
	// Без alt-screen: список рисуется прямо под командой.
	if _, err := tea.NewProgram(newModel(s)).Run(); err != nil {
		fail(err)
	}
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, theme.New(true).Error.Render("aliastool: "+err.Error()))
	os.Exit(1)
}
