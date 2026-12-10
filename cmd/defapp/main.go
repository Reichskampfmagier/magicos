// defapp — строчная утилита MagicOS для смены приложения, открывающего
// тип файла по умолчанию. Показывает связи из ~/.config/mimeapps.list
// («txt — nano», «html — firefox»): Enter открывает список приложений
// для выбранного типа, a добавляет новую связь, x убирает с подтверждением.
// Хранилище системное: трогаем только раздел [Default Applications].
package main

import (
	"fmt"
	"os"

	tea "charm.land/bubbletea/v2"

	"magicos/internal/theme"
)

func main() {
	path, err := storePath()
	if err != nil {
		fail(err)
	}
	store, err := loadStore(path)
	if err != nil {
		fail(err)
	}
	// Без alt-screen: меню рисуется прямо под командой.
	if _, err := tea.NewProgram(newModel(store, loadMimeMap(), loadAppList())).Run(); err != nil {
		fail(err)
	}
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, theme.New(true).Error.Render("defapp: "+err.Error()))
	os.Exit(1)
}
