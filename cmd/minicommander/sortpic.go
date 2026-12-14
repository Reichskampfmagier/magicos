package main

import (
	"fmt"

	tea "charm.land/bubbletea/v2"

	"magicos/internal/theme"
)

// Стрелка сортировки в верхней линии — картинкой kitty на одну клетку
// (theme.SortArrow): знаки стрелок из шрифта мелкие или тонкие. Картинки
// обеих стрелок передаются терминалу один раз (при первом размере окна и
// при смене размера клетки); пока картинки нет или терминал не kitty —
// знак GlyphDesc/GlyphAsc.

// sortPicID — первый номер картинок minicommander у терминала.
const sortPicID = 0x10D100

// sortPicKey — ключ картинки стрелки: размер клетки и направление.
func (m model) sortPicKey(down bool) string { return fmt.Sprint("sort", m.cw, m.ch, down) }

// syncPics — передать терминалу картинки стрелок, которых у него ещё нет.
func (m model) syncPics() tea.Cmd {
	if m.cw <= 0 || m.ch <= 0 || m.pics == nil {
		return nil
	}
	cw, ch, c := m.cw, m.ch, m.st.Palette.SortKey
	var specs []theme.PicSpec
	for _, down := range []bool{true, false} {
		specs = append(specs, theme.PicSpec{Key: m.sortPicKey(down), Cols: 1, Rows: 1,
			Draw: func() []byte { return theme.SortArrow(cw, ch, c, down) }})
	}
	return m.pics.Sync(specs)
}

// sortArrow — стрелка направления: картинкой, если она уже у терминала,
// иначе жирным знаком.
func (m model) sortArrow(st theme.Styles) string {
	down := !m.sortAsc
	if m.cw > 0 && m.pics != nil && m.pics.Sent(m.sortPicKey(down)) {
		return theme.PlaceholderRow(m.pics.ID(m.sortPicKey(down)), 0, 1)
	}
	g := theme.GlyphDesc
	if !down {
		g = theme.GlyphAsc
	}
	return st.SortKey.Bold(true).Render(g)
}
