package main

import (
	"magicos/internal/logo"
	"magicos/internal/theme"
)

// Логотип над рамкой — общий с экраном входа (internal/logo). В kitty —
// картинка под настоящий размер знака, в консоли — клетки знаками.

// logoSpec — картинка логотипа для терминала (по последнему размеру
// экрана). ok — логотип сейчас картинка.
func (m model) logoSpec() (theme.PicSpec, bool) {
	w, h := m.logoRoom()
	return logo.Spec(m.st, m.cw, m.ch, w, h)
}

// logoLines — строки логотипа в месте w×h знаков.
func (m model) logoLines(w, h int) []string { return logo.Lines(m.logo, m.st, m.cw, m.ch, w, h) }
