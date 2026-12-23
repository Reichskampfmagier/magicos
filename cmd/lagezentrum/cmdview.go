package main

import (
	"fmt"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"magicos/internal/theme"
)

// Как выглядят командная строка, сообщения и меню дополнения:
//
//   - командная строка — в нижней линии рамки под редактором, на месте
//     пути, режима и позиции; длинная прокручивается, курсор всегда виден;
//   - короткое сообщение — справа в той же линии (ошибка — коралловым и с
//     глифом); длинное, многострочное и :messages — окошком в рамке внизу
//     редактора;
//   - меню дополнения — окошком в рамке, как меню других утилит: у
//     командной строки — над ней, при вводе текста — под словом (не влезает
//     — над ним).

// PopupMaxH — сколько пунктов меню дополнения видно сразу.
const PopupMaxH = 10

// cmdLine — нутро нижней линии шириной w с командной строкой c и столбец
// курсора в нём.
//
//	─ :edit not█s ─────────
func (s *screen) cmdLine(st theme.Styles, c cmdline, w int) (string, int) {
	text, pos := c.text()
	prefix := st.Header.Render(c.firstc) + st.Row.Render(c.prompt) + strings.Repeat(" ", max(c.indent, 0))
	pw := lipgloss.Width(prefix)
	room := max(w-4-pw, 1) // «─ » слева, « ─» справа
	cc, tw := ansi.StringWidth(text[:pos]), ansi.StringWidth(text)
	start := 0
	if tw+1 > room { // не влезает — сдвиг, чтобы курсор был виден
		start = max(0, cc+1-room)
	}
	styled := s.styleChunks(c.content)
	if c.special != "" {
		styled = s.style(0).Styled(text)
	}
	line := st.FrameLine(1) + " " + prefix + ansi.Cut(styled, start, start+room) + " "
	return fillLine(st, line, w), min(2+pw+cc-start, w-1)
}

// styleChunks — куски текста, каждый своим оформлением.
func (s *screen) styleChunks(cs []chunk) string {
	var b strings.Builder
	for _, c := range cs {
		b.WriteString(s.style(c.attr).Styled(c.text))
	}
	return b.String()
}

// msgItem — сообщение для нижней линии: одно, в одну строку; ошибка — с
// глифом. ok — такое сообщение есть.
func (s *screen) msgItem(st theme.Styles) (string, bool) {
	if len(s.msgs) != 1 || strings.Contains(s.msgs[0].text(), "\n") {
		return "", false
	}
	m := s.msgs[0]
	item := s.styleChunks(m.chunks)
	if m.isError() {
		item = st.Error.Render(theme.GlyphError) + " " + item
	}
	return " " + item + " ", true
}

// msgLines — строки сообщений для окошка: каждая — со своим оформлением.
// :messages — вся история, иначе — сообщения на экране.
func (s *screen) msgLines(st theme.Styles) []string {
	msgs := s.msgs
	if s.historyShown {
		msgs = s.history
	}
	var out []string
	for _, m := range msgs {
		cur := ""
		if m.isError() {
			cur = st.Error.Render(theme.GlyphError) + " "
		}
		for _, c := range m.chunks {
			parts := strings.Split(c.text, "\n")
			for i, p := range parts {
				if i > 0 {
					out = append(out, cur)
					cur = ""
				}
				cur += s.style(c.attr).Styled(strings.ReplaceAll(p, "\t", "    "))
			}
		}
		out = append(out, cur)
	}
	return out
}

// msgBox — окошко сообщений шириной не больше w и высотой не больше h
// (видны последние строки); nil — показывать нечего.
func (s *screen) msgBox(st theme.Styles, w, h int) []string {
	raw := s.msgLines(st)
	if len(raw) == 0 || w < 6 || h < 3 {
		return nil
	}
	// Длинная строка переносится по словам (слишком длинное слово — по
	// знакам): поле в знак с каждой стороны.
	var lines []string
	for _, r := range raw {
		lines = append(lines, strings.Split(ansi.Wrap(r, w-4, ""), "\n")...)
	}
	if len(lines) > h-2 {
		lines = lines[len(lines)-(h-2):]
	}
	inner := 0
	for i := range lines {
		lines[i] = " " + lines[i]
		inner = max(inner, lipgloss.Width(lines[i])+1)
	}
	inner = min(inner, w-2)
	top := st.FrameLine(inner)
	if s.historyShown {
		top = st.Tabs([]theme.Tab{{Name: "messages"}}, -1, inner)
	}
	return strings.Split(st.Panel(inner+2, top, lines, st.FrameLine(inner)), "\n")
}

// popupBox — меню дополнения шириной не больше w и высотой не больше h.
// Выбранный пункт — на подложке, ярче; не влезают все — видна часть с
// выбранным, внизу — «номер/всего».
//
//	┌──────────────────┐
//	│ alpha            │
//	│ alphabet  [Buf]  │
//	└──────────── 2/3 ─┘
func (s *screen) popupBox(st theme.Styles, w, h int) []string {
	p := s.pum
	if p == nil || len(p.items) == 0 || w < 6 || h < 3 {
		return nil
	}
	n := min(len(p.items), PopupMaxH, h-2)
	off := 0
	if p.sel >= n {
		off = p.sel - n + 1
	}
	wordW, extraW := 0, 0
	extra := func(it popupItem) string { return strings.TrimSpace(it.kind + " " + it.menu) }
	for _, it := range p.items {
		wordW = max(wordW, ansi.StringWidth(it.word))
		extraW = max(extraW, ansi.StringWidth(extra(it)))
	}
	inner := 1 + wordW + 1
	if extraW > 0 {
		inner += 1 + extraW + 1
	}
	inner = min(inner, w-2)
	rows := make([]string, n)
	for i := range rows {
		it := p.items[off+i]
		word, dim := st.Gray[2], st.Gray[0]
		var bg lipgloss.Style
		if off+i == p.sel {
			bg = lipgloss.NewStyle().Background(st.Tint[theme.Inactive])
			word, dim = st.Gray[3], st.Gray[1]
		}
		r := bg.Foreground(word).Render(" " + it.word + strings.Repeat(" ", wordW-ansi.StringWidth(it.word)) + " ")
		if e := extra(it); e != "" {
			r += bg.Foreground(dim).Render(" " + e)
		}
		r = ansi.Truncate(r, inner, "")
		rows[i] = r + bg.Render(strings.Repeat(" ", max(inner-lipgloss.Width(r), 0)))
	}
	bottom := st.FrameLine(inner)
	if n < len(p.items) {
		k := "–"
		if p.sel >= 0 {
			k = fmt.Sprint(p.sel + 1)
		}
		bottom = items(st, nil, []string{st.Dim.Render(fmt.Sprintf(" %s/%d ", k, len(p.items)))}, inner)
	}
	return strings.Split(st.Panel(inner+2, st.FrameLine(inner), rows, bottom), "\n")
}

// popupAt — где поставить меню дополнения высотой bh и шириной bw в
// редакторе l (столбец и строка от его левого верхнего угла). cmdX —
// столбец начала текста командной строки в нижней линии.
func (s *screen) popupAt(l layout, bw, bh, cmdX int) (x, y int) {
	p := s.pum
	if p.cmdline {
		x, y = cmdX+p.col-2, l.h-bh // над нижней линией, слово — под словом
	} else {
		x, y = l.textX-l.editX+p.col-2, p.row+1 // под словом
		if y+bh > l.h {
			y = p.row - bh // не влезает — над ним
		}
	}
	// У левого края — зазор в столбец, как у других окошек: рамка меню не
	// слипается с рамкой окна.
	return max(min(x, l.editW-bw), 1), max(min(y, l.h-bh), 0)
}

// cmdOverlays — сообщения и меню дополнения поверх строк редактора rows.
// msgInLine — сообщение уже стоит в нижней линии.
func (m model) cmdOverlays(st theme.Styles, l layout, rows []string, msgInLine bool) []string {
	s := m.scr
	if s == nil {
		return rows
	}
	if !msgInLine || s.historyShown {
		if box := s.msgBox(st, l.editW-2, l.h); box != nil {
			rows = overlay(rows, box, 1, l.h-len(box), l.editW)
		}
	}
	if box := s.popupBox(st, l.editW, l.h); box != nil {
		x, y := s.popupAt(l, lipgloss.Width(box[0]), len(box), 2)
		rows = overlay(rows, box, x, y, l.editW)
	}
	return rows
}
