package main

import (
	"math"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"magicos/internal/theme"
)

// Окно arkancrypt (--window, служба magicos-arkancrypt, win+shift+a) — в
// рамке со всех сторон, как окна volume и wifi, размер постоянный
// (WindowCols×WindowRows). Слева — текст, справа — квадрат под значок
// состояния на всю высоту (ширина — по размеру знака терминала, чтобы
// квадрат был квадратным). Подсказки — слева в нижней линии:
//
//	┌─ arkancrypt ──────────────────────────────────────────────────────────┐
//	│  status: ◉ busy                                                       │
//	│  data   1.2 GB · home free  48.1 GB                                   │
//	│                                                                       │
//	│    ◉ nvim 4123  ~/Depot/a.txt                         ▄███▄           │
//	│  ▲ unencrypted swap · /dev/sda2                       █████           │
//	│                                                       ▀███▀           │
//	│                                                                       │
//	│                                                                       │
//	│                                                                       │
//	│  files in use                                                         │
//	└─ f close · q quit ────────────────────────────────────────────────────┘
//
// Держателей больше, чем строк, — последняя строка «+N more». Пароль может
// быть длиннее поля: точки всё равно ничего не говорят, видны последние.

// Размер окна в знаках: его задаёт служба magicos-arkancrypt (TestWindowFits).
const (
	WindowCols = 74
	WindowRows = 12
	AppID      = "magicos-arkancrypt"
)

func (m model) windowView() string {
	st := m.st.Pulse(m.now)
	w, h := m.width, m.height
	if w <= 0 || h <= 0 {
		w, h = WindowCols, WindowRows
	}
	iw, ih := w-2, max(h-2, 0)
	hints := m.hints()
	bar, fits := theme.HintBar(hints, max(iw-4, 0))
	var rows []string
	if m.help && !fits {
		for _, r := range st.HintGrid(hints, iw-4) {
			rows = append(rows, "  "+r)
		}
	} else {
		rows = m.windowRows(st, iw, ih)
	}
	bottom := st.FrameLine(1)
	switch {
	case fits && len(hints) > 0:
		bottom += " " + hintLine(st, hints) + " "
	case !fits:
		bottom += " " + fg(st.Gray[1], bar) + " "
	}
	bottom += st.FrameLine(iw - lipgloss.Width(bottom))
	top := st.FrameLine(1) + st.Selected.Render(" arkancrypt ")
	top += st.FrameLine(iw - lipgloss.Width(top))
	return st.Panel(w, top, rows, bottom)
}

// iconW — ширина квадрата под значок высотой ih строк, в знаках.
func iconW(ih int) int {
	ratio := 2.1 // знак примерно вдвое выше, чем шире
	if cw, ch := theme.CellSize(); cw > 0 && ch > 0 {
		ratio = float64(ch) / float64(cw)
	}
	return int(math.Round(float64(ih) * ratio))
}

// windowRows — ih строк шириной iw: текст слева, квадрат значка справа.
func (m model) windowRows(st theme.Styles, iw, ih int) []string {
	icW := min(iconW(ih), iw/3)
	tw := iw - icW
	head, _, fields := m.parts(st)

	// Снизу — поля, пароль системы и сообщение; над ними — список.
	var bottom []string
	if fields {
		bottom = append(bottom, m.keysLine(st, tw-1))
	}
	if m.asking {
		bottom = append(bottom, m.secretLine(st, "password", m.pass, true, tw))
	}
	if m.creating {
		bottom = append(bottom,
			m.secretLine(st, "password", m.pass, m.field == 0, tw),
			m.secretLine(st, "repeat", m.repeat, m.field == 1, tw),
			"  "+st.Dim.Render(createNote))
	}
	if m.settings && m.form != formNone {
		bottom = append(bottom, m.formLines(st, tw)...)
	}
	if m.auth != nil {
		bottom = append(bottom, m.authLine(st))
	}
	if m.status != "" {
		bottom = append(bottom, "  "+fg(m.statusColor(st), m.status))
	}
	// Над ними — ошибки и предупреждения целиком, держатели — сколько влезет.
	notes := m.noteLines(st)
	room := max(ih-len(head)-len(bottom)-len(notes), 0)
	text := append(head[:len(head):len(head)], m.holderLines(st, room)...)
	text = append(text, notes...)
	switch {
	case m.shownKey != nil:
		text = m.keyRows(st)
	case m.choosing:
		text = m.restoreRows(st, ih-len(bottom))
	case m.settings:
		text = m.settingsRows(st, tw)
	}
	text = text[:min(len(text), max(ih-len(bottom), 0))]
	for len(text)+len(bottom) < ih {
		text = append(text, "")
	}
	text = append(text, bottom...)

	state, _ := m.view()
	c := m.stateColor(st, state)
	big := theme.BigGlyph(theme.Glyph(state))
	top := (ih - len(big)) / 2
	rows := make([]string, ih)
	for i := range rows {
		t := ""
		if i < len(text) {
			t = ansi.Truncate(text[i], tw, "…")
		}
		t += strings.Repeat(" ", max(tw-lipgloss.Width(t), 0))
		icon := strings.Repeat(" ", icW)
		if j := i - top; j >= 0 && j < len(big) {
			left := (icW - theme.BigGlyphW) / 2
			icon = strings.Repeat(" ", left) + fg(c, big[j]) + strings.Repeat(" ", max(icW-left-theme.BigGlyphW, 0))
		}
		rows[i] = t + icon
	}
	return rows
}

// hintLine — подсказки для нижней линии окна: клавиша ярче, действие тише.
func hintLine(st theme.Styles, hints []theme.KeyHint) string {
	var b strings.Builder
	for i, h := range hints {
		if i > 0 {
			b.WriteString(fg(st.Gray[0], " · "))
		}
		b.WriteString(fg(st.Gray[2], h.Key) + fg(st.Gray[1], " "+h.Do))
	}
	return b.String()
}
