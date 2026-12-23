package main

import (
	"strings"

	"github.com/charmbracelet/x/ansi"
)

// Отрисовка сетки Neovim: строки ровно нужной ширины, клетки подряд с
// одним оформлением — одним куском. Фон, который Neovim не задал, не
// рисуется: под текстом — фон терминала, как у всех утилит.

// rows — сетка строками ровно w знаков, h строк. Сетка другого размера
// (Neovim ещё не ответил на новый размер окна) обрезается или
// добирается пробелами.
func (s *screen) rows(w, h int) []string {
	out := make([]string, h)
	for r := range out {
		if r < len(s.cells) {
			out[r] = s.renderRow(s.cells[r], w)
		} else {
			out[r] = strings.Repeat(" ", w)
		}
	}
	return out
}

// renderRow — одна строка сетки шириной w. Широкий знак — клетка и пустая
// клетка за ней; не влез у края или потерял левую половину — пробел.
func (s *screen) renderRow(line []cell, w int) string {
	var b, run strings.Builder
	runHl := -1
	flush := func() {
		if run.Len() > 0 {
			b.WriteString(s.style(runHl).Styled(run.String()))
			run.Reset()
		}
	}
	col := 0
	for col < w && col < len(line) {
		c := line[col]
		text, cw := c.text, 1
		if col+1 < len(line) && line[col+1].text == "" {
			cw = 2
		}
		switch tw := textWidth(text); {
		case text == "" || col+cw > w:
			text, cw = " ", 1
		case tw > cw: // Neovim считает знак узким, а терминал — широким
			text = strings.Repeat(" ", cw)
		case tw < cw: // наоборот: добрать пробелом, чтобы строка не съехала
			text += strings.Repeat(" ", cw-tw)
		}
		if c.hl != runHl {
			flush()
			runHl = c.hl
		}
		run.WriteString(text)
		col += cw
	}
	flush()
	if col < w {
		b.WriteString(strings.Repeat(" ", w-col))
	}
	return b.String()
}

// textWidth — ширина знака клетки на экране, как её считает отрисовка
// окна (ansi.StringWidth). Латиница — без подсчёта: таких клеток почти все.
func textWidth(text string) int {
	if len(text) == 1 && text[0] >= 0x20 && text[0] < 0x7f {
		return 1
	}
	return ansi.StringWidth(text)
}

// style — оформление номера hl: цвет текста — свой или обычный (Normal),
// фон — только если задан; жирный, курсив, подчёркивание, инверсия.
func (s *screen) style(hl int) ansi.Style {
	a, ok := s.attrs[hl]
	if !ok {
		a = plainAttr()
	}
	st := ansi.Style{}
	if fg := a.fg; fg != noColor || s.fg != noColor {
		if fg == noColor {
			fg = s.fg
		}
		st = st.ForegroundColor(ansi.TrueColor(fg))
	}
	if a.bg != noColor {
		st = st.BackgroundColor(ansi.TrueColor(a.bg))
	}
	if a.sp != noColor && headLevel(a) == 0 && a.sp != headPad { // метка заголовка — не цвет
		st = st.UnderlineColor(ansi.TrueColor(a.sp))
	}
	if a.bold {
		st = st.Bold()
	}
	if a.italic {
		st = st.Italic(true)
	}
	if a.strike {
		st = st.Strikethrough(true)
	}
	if a.reverse {
		st = st.Reverse(true)
	}
	switch {
	case a.undercurl:
		st = st.UnderlineStyle(ansi.UnderlineCurly)
	case a.underdouble:
		st = st.UnderlineStyle(ansi.UnderlineDouble)
	case a.underdotted:
		st = st.UnderlineStyle(ansi.UnderlineDotted)
	case a.underdashed:
		st = st.UnderlineStyle(ansi.UnderlineDashed)
	case a.underline:
		st = st.Underline(true)
	}
	return st
}
