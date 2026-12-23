package main

import (
	"slices"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"magicos/internal/theme"
)

// Окно arkancrypt (--window, служба magicos-arkancrypt, win+shift+a) — в
// рамке со всех сторон, как окна volume и wifi, размер постоянный
// (WindowCols×WindowRows). Строчный вид — точно такой же, только без
// боковых линий (framed). Слева — текст, справа — значок на всю высоту
// строк: от линий рамки до него сверху, снизу и справа поровну
// (framedPlace). В настройках «settings» — в верхней линии, правее имени.
// Подсказки — слева в нижней линии:
//
//	┌─ arkancrypt ─────────────────────────────────────────────┐
//	│  status:          ○ no archive        ┌────────────────┐ │
//	│  health:          ○ unknown           │                │ │
//	├────────────────────────────────────   │                │ │
//	│  data in archive: –                   │                │ │
//	│  home free:       48.1 GB             │     значок     │ │
//	│  password  ••••▏         us  ○ caps   │                │ │
//	│  repeat                               │                │ │
//	│  lost password = lost data            └────────────────┘ │
//	└─ enter next · ↑↓ field · esc cancel ── passwords differ ─┘
//
// Сообщение — справа в нижней линии, как в строчном виде; длинное (ошибка) —
// строками над полями (longStatus). Экран тревожной
// кнопки — то же окно: состояние, под ним линия, под ней — кто держит
// файлы (держателей больше, чем строк, — последняя «+N more»). Пароль
// может быть длиннее поля: точки всё равно ничего не говорят, видны
// последние.

// Размер окна в знаках: его задаёт служба magicos-arkancrypt (TestWindowFits).
// Высота — по самому высокому экрану: новый архив (строки состояния с
// линией, два поля, подпись) или смена пароля (настройки с линией, три
// поля). Ширина — текст (WindowText: строки состояния и подпись нового
// архива) и значок на всю высоту; значку не хватает места — он меньше,
// текст не сужается. Ключ восстановления длиннее — на его экране значка
// нет.
const (
	WindowCols = 62
	WindowRows = 10
	WindowText = 38
	IconGap    = 2 // пустые колонки между текстом и значком
	AppID      = "magicos-arkancrypt"
)

func (m model) windowView() string {
	st := m.st.Pulse(m.now)
	w, _ := m.frameSize()
	top, rows, bottom := m.framed(st)
	return st.Panel(w+2, top, rows, bottom)
}

// frameSize — место внутри рамки: в окне — размер окна без линий, в
// строчном виде — то же, что в окне (уже, если терминал узкий).
func (m model) frameSize() (iw, ih int) {
	if m.window {
		w, h := m.width, m.height
		if w <= 0 || h <= 0 {
			w, h = WindowCols, WindowRows
		}
		return w - 2, max(h-2, 0)
	}
	iw = WindowCols - 2
	if m.width > 0 {
		iw = min(m.width, iw)
	}
	return iw, WindowRows - 2
}

// framed — верхняя линия, строки и нижняя линия шириной frameSize: общие
// для окна (в рамке) и строчного вида (без боковых линий).
func (m model) framed(st theme.Styles) (top string, rows []string, bottom string) {
	iw, ih := m.frameSize()

	// Сообщение — справа в нижней линии, подсказкам — остальное место.
	tail, tailW := "", 0
	if m.status != "" && m.statusFits(iw) {
		tail = " " + fg(m.statusColor(st), m.status) + " " + st.FrameLine(1)
		tailW = lipgloss.Width(m.status) + 3
	}
	hints := m.hints()
	bar, fits := theme.HintBar(hints, max(iw-4-tailW, 0))
	if m.help && !fits {
		for _, r := range st.HintGrid(hints, iw-4) {
			rows = append(rows, "  "+r)
		}
		for len(rows) < ih {
			rows = append(rows, "")
		}
	} else {
		rows = m.windowRows(st, iw, ih)
	}
	bottom = st.FrameLine(1)
	switch {
	case fits && len(hints) > 0:
		bottom += " " + hintLine(st, hints) + " "
	case !fits:
		bottom += " " + fg(st.Gray[1], bar) + " "
	}
	bottom += st.FrameLine(iw-lipgloss.Width(bottom)-tailW) + tail
	top = m.title(st)
	top += st.FrameLine(iw - lipgloss.Width(top))
	return top, rows, bottom
}

// windowRows — ih строк шириной iw: текст слева, значок справа. Поля
// паролей — внизу, над ними — длинное сообщение; раскладка и Caps Lock — над
// полями, а если строки нет — справа в первом поле. Сообщению и полям место
// есть всегда, остальному — сколько осталось.
func (m model) windowRows(st theme.Styles, iw, ih int) []string {
	box := m.iconBox()
	box.rows = ih
	tw, gap := iw-box.cols, ""
	if box.cols > 0 {
		tw, gap = tw-IconGap, strings.Repeat(" ", IconGap)
	}
	long := m.longStatus(st, iw, tw)
	long = long[:min(len(long), max(ih-1, 0))]

	var text, bottom []string
	var notes [][]string
	var fields func(w int) []string // поля паролей шириной w
	switch {
	case m.panicView:
		text, bottom = m.panicRows(st, tw, ih-len(long)), m.fieldLines(st, tw)
	case m.shownKey != nil:
		text = m.keyRows(st, tw, ih)
		long = nil // ключ — целиком, что бы ни случилось
	case m.choosing:
		text = m.restoreRows(st, ih-len(long))
	case m.settings:
		text = m.settingsRows(st, tw)
		if m.form != formNone {
			fields = func(w int) []string { return m.formLines(st, w) }
		} else if m.auth != nil {
			bottom = m.fieldLines(st, tw)
		}
	default:
		text, notes = m.parts(st, tw)
		fields = func(w int) []string { return m.fieldLines(st, w) }
	}
	if fields != nil {
		bottom = fields(tw)
	}
	field := len(long) // где в bottom первое поле
	bottom = append(long, bottom...)
	text = append(text, fitNotes(st, notes, ih-len(bottom)-len(text), tw)...)
	text = text[:min(len(text), max(ih-len(bottom), 0))]
	// Раскладка и Caps Lock — строкой над полями, а нет места — справа в
	// первом поле (оно короче).
	if m.keysNeeded() && field < len(bottom) {
		keys := m.keys(st)
		if len(text)+len(bottom) < ih {
			bottom = slices.Insert(bottom, field, m.keysLine(st, tw-1))
		} else {
			bottom[field] = rightIn(fields(tw - 1 - lipgloss.Width(keys) - 2)[0], keys, tw-1)
		}
	}
	for len(text)+len(bottom) < ih {
		text = append(text, "")
	}
	text = append(text, bottom...)

	icon := m.iconRows(st, box)
	rows := make([]string, max(ih, 0))
	for i := range rows {
		t := ""
		if i < len(text) {
			t = ansi.Truncate(text[i], tw, "…")
		}
		rows[i] = pad(t, tw) + gap + icon[i]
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
