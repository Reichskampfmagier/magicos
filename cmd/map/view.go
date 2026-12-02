package main

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"magicos/internal/theme"
)

// coords — координаты прицела всегда одной ширины («50.43333 N  30.51667 E»):
// в нижней линии рамки ширина не прыгает.
func coords(lat, lon float64) string {
	ns, ew := "N", "E"
	if lat < 0 {
		ns, lat = "S", -lat
	}
	if lon < 0 {
		ew, lon = "W", -lon
	}
	return fmt.Sprintf("%8.5f %s %9.5f %s", lat, ns, lon, ew)
}

// View — кадр. Если с прошлого кадра ничего видимого не менялось (ver тот
// же), — готовый: Bubble Tea зовёт View после каждого сообщения, а при
// перетаскивании kitty шлёт их на каждый пиксель.
func (m model) View() tea.View {
	if m.vc != nil && m.vc.ok && m.vc.ver == m.ver {
		return m.vc.v
	}
	v := tea.NewView(m.render())
	v.AltScreen = true                      // полноэкранная: в карте задерживаешься
	v.KeyboardEnhancements = theme.Keyboard // клавиши на любой раскладке
	v.MouseMode = tea.MouseModeCellMotion   // клики и перетаскивание
	if m.vc != nil {
		*m.vc = viewCache{ver: m.ver, v: v, ok: true}
	}
	return v
}

// viewCache — последний кадр и номер состояния, из которого он собран.
// Общий для всех копий модели — указатель.
type viewCache struct {
	ver int
	v   tea.View
	ok  bool
}

// render — весь кадр.
func (m model) render() string {
	if m.width <= 0 || m.height <= 0 {
		return ""
	}
	st := m.st.Pulse(m.now) // «грузится» мигает
	l := m.layout()
	if l.small {
		return lipgloss.Place(m.width, m.height, lipgloss.Center, lipgloss.Center,
			lipgloss.JoinVertical(lipgloss.Center,
				st.Row.Render("window too small"),
				st.Dim.Render(fmt.Sprintf("needs %d×%d", MinW, MinH))))
	}
	return m.frame(st, l) + "\n" + m.hintRow(st)
}

// row — строка внутри рамки ровно нужной ширины; joinL, joinR — она
// стыкуется с рамкой слева (├) или справа (┤): это линия.
type row struct {
	s            string
	joinL, joinR bool
}

// frame — рамка с содержимым. Собирается без измерения строк (в отличие от
// theme.Panel): строки карты — сотни заполнителей kitty, и мерить их на
// каждом кадре слишком долго — перетаскивание мышью отставало бы.
func (m model) frame(st theme.Styles, l layout) string {
	var b strings.Builder
	b.WriteString(joint(st, "┌") + m.topLine(st, l) + joint(st, "┐") + "\n")
	for _, r := range m.innerRows(st, l) {
		left, right := "│", "│"
		if r.joinL {
			left = "├"
		}
		if r.joinR {
			right = "┤"
		}
		b.WriteString(joint(st, left) + r.s + joint(st, right) + "\n")
	}
	b.WriteString(joint(st, "└") + m.bottomLine(st, l) + joint(st, "┘"))
	return b.String()
}

// hintRow — строка под рамкой: подсказки клавиш (или «h help», если не
// влезли) либо ошибка последнего действия.
func (m model) hintRow(st theme.Styles) string {
	if m.err != "" {
		return ansi.Truncate("  "+st.Error.Render(theme.GlyphError+" "+m.err), m.width, "…")
	}
	bar, _ := theme.HintBar(m.hints(), m.hintW())
	return "  " + st.Hint.Render(bar)
}

// joint — знак рамки цветом рамки: стык ┬ ┴ ┤ или вертикальная линия.
// Прямой командой цвета: знаков рамки на кадре сотни, а Lip Gloss на
// каждом мерил бы строку.
func joint(st theme.Styles, r string) string {
	return ansi.Style{}.ForegroundColor(st.Line).Styled(r)
}

// fillLine — s, добитая линией рамки до ширины w (длинная — обрезается).
func fillLine(st theme.Styles, s string, w int) string {
	if lipgloss.Width(s) > w {
		return ansi.Truncate(s, w, "")
	}
	return s + st.FrameLine(w-lipgloss.Width(s))
}

// pad — s, добитая пробелами до ширины w (длинная — обрезается).
func pad(s string, w int) string {
	s = ansi.Truncate(s, w, "")
	return s + strings.Repeat(" ", max(w-lipgloss.Width(s), 0))
}

// title — подпись панели в линии рамки шириной w; у панели с фокусом —
// тёмным по светлому, как текущая вкладка.
func title(st theme.Styles, name string, focused bool, w int) string {
	cur := -1
	if focused {
		cur = 0
	}
	return fillLine(st, st.FrameLine(1)+st.TabRow([]theme.Tab{{Name: name}}, cur), w)
}

// topLine — нутро верхней линии. С верхним блоком — подписи его секций,
// без него — вкладки режима слева и акцента справа над картой и подпись
// objects над ней.
func (m model) topLine(st theme.Styles, l layout) string {
	if l.top {
		var b string
		for i, sp := range l.sections {
			if i > 0 {
				b += joint(st, "┬")
			}
			b += title(st, sectionNames[sp.sec], false, sp.w)
		}
		return b
	}
	top := m.tabsLine(st, l.mapW)
	if l.objects {
		top += joint(st, "┬") + title(st, m.rightName(), m.focus == focusObjects, ObjectsW)
	}
	return top
}

// tabsLine — вкладки режима и акцента в линии шириной w. Не влезают —
// только текущие, потом только текущий режим.
func (m model) tabsLine(st theme.Styles, w int) string {
	tabs := func(names []string) []theme.Tab {
		t := make([]theme.Tab, len(names))
		for i, n := range names {
			t[i] = theme.Tab{Name: n}
		}
		return t
	}
	mode, emph := tabs(modeNames), tabs(emphNames)
	for _, try := range [][2]string{
		{st.TabRow(mode, m.mode), st.TabRow(emph, m.emph)},
		{st.TabRow(mode[m.mode:m.mode+1], 0), st.TabRow(emph[m.emph:m.emph+1], 0)},
	} {
		a, b := try[0], try[1]
		if gap := w - lipgloss.Width(a) - lipgloss.Width(b) - 2; gap >= 1 {
			return st.FrameLine(1) + a + st.FrameLine(gap) + b + st.FrameLine(1)
		}
	}
	return fillLine(st, st.FrameLine(1)+st.TabRow(mode[m.mode:m.mode+1], 0), w)
}

// innerRows — строки внутри рамки, каждая шириной m.width-2: верхний
// блок и линия под ним, ниже — карта, справа — objects.
func (m model) innerRows(st theme.Styles, l layout) []row {
	h := innerH(m.height)
	var rows []row
	if l.top {
		for _, r := range m.topRows(st, l) {
			rows = append(rows, row{s: r})
		}
		rows = append(rows, row{s: m.topRule(st, l), joinL: true, joinR: true})
		h -= TopH + 1
	}
	var left []row
	for _, r := range m.mapRows(st, l) { // уже ровно l.mapW
		left = append(left, row{s: r})
	}
	if !l.objects {
		return append(rows, left...)
	}
	obj := m.objectsRows(st, h)
	for i, r := range left {
		bar := "│"
		if r.joinL {
			bar = "┤" // стык линии над images с линией objects
		}
		r.s += joint(st, bar) + pad(obj[i], ObjectsW)
		rows = append(rows, r)
	}
	return rows
}

// topRows — строки верхнего блока: секции через «│».
func (m model) topRows(st theme.Styles, l layout) []string {
	rows := make([]string, TopH)
	for i, sp := range l.sections {
		cell := m.section(st, sp.sec, sp.w-1) // первый знак — курсор выбора
		for r := range rows {
			if i > 0 {
				rows[r] += joint(st, "│")
			}
			c := ""
			if r < len(cell) {
				c = cell[r]
			}
			rows[r] += pad(m.pickLead(sp.sec, r)+c, sp.w)
		}
	}
	return rows
}

// topRule — линия под верхним блоком: стыки ┴ с секциями, ┼ — с линией
// objects, на ней — подпись objects.
func (m model) topRule(st theme.Styles, l layout) string {
	var b string
	for i, sp := range l.sections {
		last := i == len(l.sections)-1
		switch {
		case i == 0:
		case last && l.objects:
			b += joint(st, "┼")
		default:
			b += joint(st, "┴")
		}
		switch {
		case last && l.objects:
			b += title(st, m.rightName(), m.focus == focusObjects, sp.w)
		case sp.sec == secMode: // быстрые метки — в линии справа, как координаты внизу
			b += items(st, nil, []string{" " + m.marksRow(st, sp.w-4) + " "}, sp.w)
		default:
			b += st.FrameLine(sp.w)
		}
	}
	return b
}

// section — содержимое секции верхнего блока шириной w, по строке на ряд.
func (m model) section(st theme.Styles, s section, w int) []string {
	label := func(name string, w int) string { return st.Header.Render(pad(name, w)) }
	dash := st.Row.Render("—")
	switch s {
	case secAPI:
		rs, rn := m.regionState()
		is, in := m.imageryState()
		return []string{
			label("region", 9) + m.source(st, rs) + " " + st.Row.Render(rn),
			label("tiles", 9) + m.source(st, m.tilesState()) + " " + st.Row.Render(m.tilesNote()),
			label("imagery", 9) + m.source(st, is) + " " + st.Row.Render(in),
		}
	case secImage:
		if m.sentinelOn() {
			date, cloud := dash, -1.0
			if s, ok := m.s2Scene(); ok {
				date, cloud = st.Row.Render(s.date), s.cloud // облачность — у шкалы
			}
			return []string{label("date:", 9) + date, label("source:", 9) + st.Row.Render("Sentinel-2 10 m"),
				label("clouds:", 9) + m.cloudBar(st, m.cloudMax(), cloud)}
		}
		date, src := dash, dash
		if m.wantsMeta() {
			if m.meta.date != "" {
				date = st.Row.Render(m.meta.date)
			}
			if m.meta.src != "" {
				src = st.Row.Render(m.meta.src)
			}
			if m.meta.err != "" {
				date = st.Error.Render(m.meta.err)
			}
		}
		return []string{label("date:", 9) + date, label("source:", 9) + src,
			label("clouds:", 9) + dash} // облачность — у Sentinel
	case secMode:
		return []string{buttons(st, modeNames, m.mode), st.Row.Render(modeAbout[m.mode]),
			label("source:", 8) + buttons(st, imageryNames, m.imagery)}
	case secEmph:
		return []string{buttons(st, emphNames, m.emph), st.Row.Render(emphAbout[m.emph])}
	}
	return nil
}

// markLook — как показать слот i: пустой — серый, заданный — зелёный
// (отмеченная кнопка), карта сейчас ровно на нём — оранжевый (текущая).
func (m model) markLook(i int) (st theme.State, current bool) {
	switch mk := m.marks[i]; {
	case mk == nil:
		return theme.Inactive, false
	case mk.View == m.view:
		return theme.Paused, true
	}
	return theme.Active, false
}

// marksRow — быстрые метки рядом 1…9, 0 шириной до w: с графикой —
// квадратами картинкой (marksbar.go), без неё — ячейками (theme.Cell);
// тесно — одни цифры через пробел.
func (m model) marksRow(st theme.Styles, w int) string {
	if cols := marksCols(m.gfx.cw, m.gfx.ch); m.gfx.state == gfxOK && cols > 0 && cols <= w {
		return theme.PlaceholderCells(MarksBarID, 0, 0, cols)
	}
	cells := make([]string, NMarks)
	digits := make([]string, NMarks)
	for i := range cells {
		k := markKey(i)
		s, cur := m.markLook(i)
		switch {
		case s == theme.Inactive:
			cells[i] = st.Cell(s, k, false)
			digits[i] = st.Dim.Render(k)
		case cur:
			cells[i] = st.Cell(s, k, true)
			digits[i] = lipgloss.NewStyle().Foreground(st.Color(s)).Render(k)
		default:
			cells[i] = st.MarkCell(s, k)
			digits[i] = lipgloss.NewStyle().Foreground(st.Color(s)).Render(k)
		}
	}
	if row := strings.Join(cells, ""); lipgloss.Width(row) <= w {
		return row
	}
	return strings.Join(digits, " ")
}

// Что значат режим и акцент — вторая строка их секций.
var (
	modeAbout = []string{"satellite image", "image + map lines", "map"}
	emphAbout = []string{"all lines alike", "railways stand out", "roads stand out"}
)

// buttons — ряд кнопок: все варианты, текущий — ярче (theme.Button).
func buttons(st theme.Styles, names []string, cur int) string {
	b := make([]string, len(names))
	for i, n := range names {
		b[i] = st.Button(theme.Inactive, n, i == cur)
	}
	return strings.Join(b, " ")
}

// rightName — подпись правой панели: objects или regions (M).
func (m model) rightName() string {
	if m.rg.on {
		return "regions"
	}
	return "objects"
}

// objectsRows — правая панель высотой h: regions (M) или дерево объектов
// открытого холста (groups.go).
func (m model) objectsRows(st theme.Styles, h int) []string {
	if m.rg.on {
		return m.regionsRows(st, ObjectsW, h)
	}
	return m.objectsTree(st, h)
}

// mapRows — место карты: l.mapH строк по l.mapW знаков. Поверх — меню V
// или подсказки сеткой.
func (m model) mapRows(st theme.Styles, l layout) []string {
	var rows []string
	switch {
	case m.picView != "" && m.gfx.state == gfxOK: // картинка точки — на месте карты
		return m.viewRows(st, l)
	case m.gridShown():
		rows = append([]string{""}, st.HintGrid(m.hints(), l.mapW-2)...)
		for i := range rows {
			rows[i] = " " + rows[i]
		}
		rows = fitRows(rows, l.mapW, l.mapH)
	case m.gfx.state == gfxOK:
		rows = m.imageRows(l) // подпись OSM — в картинке (labels.go)
	case m.gfx.state == gfxNone:
		rows = fitRows(m.textMap(st, l), l.mapW, l.mapH)
	default: // ждём ответа терминала — пусто
		rows = fitRows(nil, l.mapW, l.mapH)
	}
	if m.menu != menuNone {
		rows = overlay(rows, m.menuBox(st), 1, 0, l.mapW)
	}
	if m.pick.on && !m.pickVisible(l) {
		rows = overlay(rows, m.pickBox(st), 1, 0, l.mapW)
	}
	return rows
}

// textMap — карта без графики: сообщение, что нужен протокол графики
// kitty, и координаты прицела.
func (m model) textMap(st theme.Styles, l layout) []string {
	wrap := st.Row.Width(max(l.mapW-2, 1)).Align(lipgloss.Center) // узко — в несколько строк
	body := lipgloss.JoinVertical(lipgloss.Center,
		wrap.Render("the map needs the kitty graphics protocol"),
		"",
		st.Header.Render("crosshair  ")+st.Row.Render(coords(m.view.Lat, m.view.Lon)),
	)
	return strings.Split(lipgloss.Place(l.mapW, l.mapH, lipgloss.Center, lipgloss.Center, body), "\n")
}

// fitRows — ровно h строк ширины w.
func fitRows(rows []string, w, h int) []string {
	out := make([]string, h)
	for i := range out {
		if i < len(rows) {
			out[i] = pad(rows[i], w)
		} else {
			out[i] = strings.Repeat(" ", w)
		}
	}
	return out
}

// overlay кладёт box поверх rows ширины w: левый верхний угол — в знаке x
// строки y. Что не влезло — обрезается.
func overlay(rows, box []string, x, y, w int) []string {
	out := append([]string(nil), rows...)
	for i, b := range box {
		r := y + i
		if r < 0 || r >= len(out) {
			continue
		}
		base := out[r]
		bw := min(lipgloss.Width(b), max(w-x, 0))
		out[r] = ansi.Truncate(base, x, "") + ansi.Truncate(b, bw, "") + ansi.TruncateLeft(base, x+bw, "")
	}
	return out
}

// bottomLine — нутро нижней линии: под картой — координаты прицела, зум
// и линейка; под objects (или справа) — холст и состояние источников.
func (m model) bottomLine(st theme.Styles, l layout) string {
	left := []string{
		" " + st.Row.Render(coords(m.view.Lat, m.view.Lon)) + " ",                   // координаты прицела
		" " + st.Header.Render("z ") + st.Row.Render(fmt.Sprint(m.view.Zoom)) + " ", // зум
		m.scaleItem(st), // масштабная линейка (scale.go)
	}

	right := []string{
		" " + m.canvasBottom(st) + " ",
		" " + m.source(st, m.tilesState()) + st.Header.Render(" tiles  ") +
			m.source(st, theme.Inactive) + st.Header.Render(" imagery") + " ",
	}
	if l.objects {
		return items(st, left, nil, l.mapW) + joint(st, "┴") + items(st, nil, right, ObjectsW)
	}
	return items(st, left, right, m.width-2)
}

// source — состояние источника данных: глиф цветом состояния.
func (m model) source(st theme.Styles, s theme.State) string { return st.Glyph(s) }

// items — линия рамки шириной w: left — слева, right — справа, через «─».
// Не влезают — сначала убираются левые из right, потом последние из left.
func items(st theme.Styles, left, right []string, w int) string {
	join := func(it []string) string {
		var b string
		for i, s := range it {
			if i > 0 {
				b += st.FrameLine(1)
			}
			b += s
		}
		return b
	}
	for {
		l, r := join(left), join(right)
		gap := w - lipgloss.Width(l) - lipgloss.Width(r) - 2
		if gap >= 0 || (len(left) == 0 && len(right) == 0) {
			return fillLine(st, st.FrameLine(1)+l+st.FrameLine(gap)+r+st.FrameLine(1), w)
		}
		if len(right) > 0 {
			right = right[1:]
		} else if len(left) > 1 {
			left = left[:len(left)-1]
		} else {
			return fillLine(st, st.FrameLine(1)+l, w)
		}
	}
}
