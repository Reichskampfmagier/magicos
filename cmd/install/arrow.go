package main

import (
	"fmt"
	"image/color"

	"charm.land/lipgloss/v2"

	"magicos/internal/theme"
)

// Стрелки в цепочке шагов user — как в powermenu: линия «──» и
// наконечник. В kitty наконечник — картинка (theme.ArrowHead) своего
// цвета, когда она уже у терминала; до того и без картинок — знак.

const arrowID = 0x10C200

// arrowColors — цвета линий цепочки: впереди, пройдено и от текущего
// шага (оранжевый мигает: горит или погашен до тёмного).
func (m model) arrowColors() []color.Color {
	st := m.st
	return []color.Color{st.Gray[0], st.Shade(st.Active), st.Progress, st.Shade(st.Progress)}
}

// arrowKey — ключ картинки наконечника цвета c.
func (m model) arrowKey(c color.Color) string { return fmt.Sprint(m.cw, m.ch, c) }

// arrowSpecs — картинки наконечников для терминала; нет картинок — ни одной.
func (m model) arrowSpecs() []theme.PicSpec {
	if m.cw <= 0 || m.ch <= 0 {
		return nil
	}
	var out []theme.PicSpec
	for _, c := range m.arrowColors() {
		cw, ch := m.cw, m.ch
		out = append(out, theme.PicSpec{Key: m.arrowKey(c), Cols: 1, Rows: 1, Draw: func() []byte { return theme.ArrowHead(cw, ch, c) }})
	}
	return out
}

// arrowLink — « ──▶ » цветом c; все одной ширины.
func (m model) arrowLink(c color.Color) string {
	line := lipgloss.NewStyle().Foreground(c)
	if m.cw > 0 && m.arrows.Sent(m.arrowKey(c)) {
		return line.Render(" ──") + theme.PlaceholderRow(m.arrows.ID(m.arrowKey(c)), 0, 1) + " "
	}
	return line.Render(" ──" + theme.GlyphArrow + " ")
}
