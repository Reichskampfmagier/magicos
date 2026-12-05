package main

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"magicos/internal/theme"
	"magicos/internal/wifi"
)

// Экран — весь терминал, всё по центру: маленькое «welcome to», логотип,
// линия под ним и меню в рамке. Наверху рамки — «installer», как у
// остальных утилит. Внутри — две части: слева пункты, справа содержимое
// пункта под курсором; под ними отдельным блоком — install. Линия над
// install тускнеет, когда всё обязательное задано: путь к установке открыт.
// Подсказки клавиш — по центру нижней линии рамки.
//
//	                    welcome to
//	                 MAGICOS (картинка)
//	  ──────────────────────────────────────────
//
//	┌─ installer ───────────┬──────────────────────────────────┐
//	│  ● network            │ user  ○ —                        │
//	│  ● keyboard           │                                  │
//	│  ● hostname           │ your account: name and password  │
//	│› ○ user               │                                  │
//	│  ○ disk               │                                  │
//	│                       │                                  │
//	├───────────────────────┴──────────────────────────────────┤
//	│  install magicos   user, disk first                      │
//	└──────────── ↑↓ move · enter open · q quit ───────────────┘
const (
	leftMin  = 14         // левая часть — не уже (и не уже заголовка в верхней линии)
	rightMax = wifi.Width // правая часть — не шире: в ней помещается окно Wi-Fi с антенной
	rightMin = 30
	panelIn  = 12 // строк в двух частях: окно Wi-Fi — верхний блок и пять сетей
	panelH   = panelIn + 4
	aboveLog = 2 // «welcome to» и пустая строка под ним
	belowLog = 3 // линия и пустые строки до рамки
)

// about — что настраивается в пункте: строка под заголовком справа.
var about = [...]string{
	itemNetwork:  "connect to the internet: cable or wi-fi",
	itemKeyboard: "keyboard layouts",
	itemHostname: "name of this computer in the network",
	itemUser:     "your account: name and password",
	itemDisk:     "where magicos goes",
}

func (m model) View() tea.View {
	v := tea.NewView(m.render())
	v.AltScreen = true                      // полноэкранная: в установщике задерживаешься
	v.KeyboardEnhancements = theme.Keyboard // клавиши на любой раскладке
	return v
}

// size — размер экрана; до первого сообщения о нём — обычный терминал.
func (m model) size() (int, int) {
	if m.width <= 0 || m.height <= 0 {
		return 80, 24
	}
	return m.width, m.height
}

// title — нутро верхней линии рамки до стыка частей: «─ installer ».
func (m model) title() string {
	st := m.st
	return st.FrameLine(1) + st.TabRow([]theme.Tab{{Name: "installer"}}, 0)
}

// widths — ширина левой и правой частей на экране шириной w.
func (m model) widths(w int) (left, right int) {
	left = max(leftMin, lipgloss.Width(m.title())+1)
	return left, max(min(rightMax, w-2-left-1-2), rightMin)
}

// rightWidth — ширина правой части на экране шириной w.
func (m model) rightWidth(w int) int {
	_, r := m.widths(w)
	return r
}

// logoRoom — место под логотип: всё, что осталось от рамки и подписей.
func (m model) logoRoom() (int, int) {
	w, h := m.size()
	return w - 4, h - panelH - aboveLog - belowLog - 1
}

func (m model) render() string {
	w, h := m.size()
	st := m.st
	lw, rw := m.widths(w)
	inner := lw + 1 + rw

	// Две части: слева пункты, справа содержимое или, пока h зажата,
	// подсказки сеткой.
	bar, fits := theme.HintBar(m.hints(), inner-4)
	left := m.leftLines(lw)
	right := m.rightLines(rw)
	if m.help && !fits {
		right = st.HintGrid(m.hints(), rw-2)
		for i := range right {
			right[i] = " " + right[i]
		}
	}
	if !fits {
		bar = theme.HintsKey
	}
	line := lipgloss.NewStyle().Foreground(st.Line)
	rows := make([]string, 0, panelIn+2)
	for i := range panelIn {
		var l, r string
		if i < len(left) {
			l = left[i]
		}
		if i < len(right) {
			r = right[i]
		}
		sep := "│"
		if strings.HasPrefix(ansi.Strip(r), "─") { // линия справа стыкуется с разделителем частей
			sep = "├"
		}
		rows = append(rows, pad(l, lw)+line.Render(sep)+pad(r, rw))
	}
	// Линия над install: еле видна, когда всё обязательное задано; стык
	// с разделителем частей — всегда цвета рамки.
	sep := line
	if m.ready() {
		sep = lipgloss.NewStyle().Foreground(st.Faint(st.Line))
	}
	rows = append(rows, sep.Render(strings.Repeat("─", lw))+line.Render("┴")+sep.Render(strings.Repeat("─", rw)), m.installLine(inner))

	title := m.title()
	top := title + st.FrameLine(lw-lipgloss.Width(title)) + line.Render("┬") + st.FrameLine(rw)
	panel := st.Panel(inner+2, top, rows, st.FrameLabel(inner, " "+st.Hint.Render(bar)+" "))

	// Над рамкой — логотип, если есть место.
	var lines []string
	if gw, gh := m.logoRoom(); gh >= 1 {
		logo := m.logoLines(gw, gh)
		width := 0
		for _, l := range logo {
			width = max(width, lipgloss.Width(l))
		}
		line := lipgloss.NewStyle().Foreground(st.Faint(st.Accent2)).
			Render(strings.Repeat("─", min(w-4, max(width+8, lipgloss.Width(panel)))))
		lines = append([]string{st.Header.Render("welcome to"), ""}, logo...)
		lines = append(lines, "", line, "", "")
	}
	lines = append(lines, panel)
	for i := range lines {
		lines[i] = lipgloss.PlaceHorizontal(w, lipgloss.Center, lines[i])
	}
	return lipgloss.PlaceVertical(h, lipgloss.Center, strings.Join(lines, "\n"))
}

// leftLines — левая часть шириной w: пункты.
func (m model) leftLines(w int) []string {
	st := m.st
	var out []string
	for i := range nSettings {
		s := m.state(i)
		name := pad(itemNames[i], w-4)
		switch {
		case m.cursor == i:
			hl := st.Highlight(s)
			out = append(out, st.Cursor.Render(theme.GlyphCursor)+hl.Render(" ")+st.GlyphOn(s)+hl.Render(" "+name))
		case m.untouched(i):
			out = append(out, "  "+st.Dim.Render(theme.Glyph(s)+" "+name))
		default:
			out = append(out, "  "+st.Glyph(s)+" "+st.Row.Render(name))
		}
	}
	return out
}

// installLine — блок install шириной w: доступен, когда всё обязательное
// задано; иначе — чего не хватает. С вопросом — «install?».
func (m model) installLine(w int) string {
	st := m.st
	label := "install magicos"
	cur := m.cursor == itemInstall
	lead := "  "
	if cur {
		lead = st.Cursor.Render(theme.GlyphCursor) + " "
	}
	var l string
	switch {
	case !m.ready():
		l = st.Dim.Render(label + "   " + trunc(strings.Join(m.missing(), ", ")+" first", w-len(label)-6))
	case m.flashing():
		l = " " + st.Row.Render(label) + " "
		if m.flashOn() {
			l = st.Button(theme.Active, label, true)
		}
	default:
		l = st.Button(theme.Active, label, cur) // всё готово — зелёная кнопка
	}
	if m.ask {
		l += " " + st.Chip(theme.Alert, "install?")
	}
	return lead + l
}

// rightLines — правая часть шириной w: содержимое пункта под курсором.
func (m model) rightLines(w int) []string {
	switch m.cursor {
	case itemInstall:
		if m.inst.on {
			return m.runLines(w)
		}
		return m.installLines(w)
	case itemNetwork:
		return m.networkLines(w)
	case itemUser:
		return m.userLines(w)
	case itemHostname:
		return m.hostLines(w)
	case itemKeyboard:
		return m.kbdLines(w)
	case itemDisk:
		if m.layout.on {
			return m.layoutLines(w)
		}
		return m.diskLines(w)
	}
	out := m.itemHead(m.cursor, w)
	if m.inside {
		out = append(out, "", " "+m.st.Dim.Render("not ready yet"))
	}
	return out
}

// itemHead — заголовок пункта справа: имя, состояние и значение, под ними —
// что в нём настраивается.
func (m model) itemHead(i item, w int) []string {
	st := m.st
	title := st.Header
	if m.inside {
		title = st.Selected // курсор здесь — заголовок ярче
	}
	value := "—"
	if m.done[i] {
		value = m.value[i]
	}
	return []string{
		" " + title.Render(itemNames[i]) + "  " + st.Glyph(m.state(i)) + " " + st.Row.Render(value),
		"",
		" " + st.Header.Render(trunc(about[i], w-2)),
	}
}

// splitLines — строки текста; пустой текст — ни одной.
func splitLines(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(s, "\n")
}

// installLines — правая часть у install: что выбрано и чего не хватает.
func (m model) installLines(w int) []string {
	st := m.st
	var out []string
	for i := range nSettings {
		value := "—"
		if m.done[i] {
			value = m.value[i]
		}
		out = append(out, " "+st.Glyph(m.state(i))+" "+st.Header.Render(pad(itemNames[i], 10))+st.Row.Render(value))
	}
	zone, zs, gs := "—", theme.Inactive, st
	switch m.tz {
	case tzLooking:
		zone, zs, gs = "looking up…", theme.Progress, st.Pulse(m.now) // идёт процесс — мигает
	case tzFound:
		zone, zs = m.zone, theme.Active
	case tzFailed:
		zone, zs = m.zone+" · not found", theme.Active
	}
	out = append(out, " "+gs.Glyph(zs)+" "+st.Header.Render(pad("timezone", 10))+st.Row.Render(zone), "")
	switch {
	case !m.ready():
		out = append(out, " "+st.Dim.Render(trunc(strings.Join(m.missing(), ", ")+" first", w-2)))
	case m.saveErr != "":
		out = append(out, " "+st.Error.Render(trunc(theme.GlyphError+" "+m.saveErr, w-2)))
	case m.saved != "":
		out = append(out, " "+st.Row.Render(trunc("dry run: saved to "+m.saved, w-2)))
	default:
		out = append(out, " "+st.Row.Render("ready to install"))
	}
	return out
}

// pad дополняет строку пробелами до ширины n знаков.
func pad(s string, n int) string {
	return s + strings.Repeat(" ", max(n-lipgloss.Width(s), 0))
}

// trunc обрезает простую строку (без цветов) до n знаков.
func trunc(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:max(n-1, 0)]) + "…"
	}
	return s
}

// readyFlash — сколько мигает кнопка install, когда всё стало настроено.
const readyFlash = 6 * theme.AlertHalf

// flashing — кнопка install ещё мигает; flashOn — и сейчас горит (резко,
// каждую четверть секунды, начиная с горения).
func (m model) flashing() bool {
	d := m.now.Sub(m.readyAt)
	return !m.readyAt.IsZero() && d >= 0 && d < readyFlash
}

func (m model) flashOn() bool { return m.now.Sub(m.readyAt)/theme.AlertHalf%2 == 0 }
