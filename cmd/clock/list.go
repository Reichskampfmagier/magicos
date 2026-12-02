package main

import (
	"image/color"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"magicos/internal/clock"
	"magicos/internal/theme"
)

// Экраны со списком (таймеры, будильники, секундомеры) устроены одинаково: сверху
// крупное табло выбранного, под линией — список. Табло правится на месте
// (A — новое, F — изменить), имя — в строке списка (N).

// item — строка списка. Строка с header — заголовок группы (например,
// день в списке событий): курсор на неё не встаёт; header " " — пустая
// строка между группами.
type item struct {
	id     uint32
	name   string
	state  theme.State // глиф и подложка под курсором
	color  color.Color // цвет глифа и табло
	info   string      // после глифа: время, статус
	header string
}

func two(n int) string {
	if n < 10 {
		return "0" + strconv.Itoa(n)
	}
	return strconv.Itoa(n)
}

// board — крупное табло: блоки по две цифры через двоеточие, цвета col.
// Пока открыт редактор, блоки берутся из него, выбранный мигает.
func (m model) board(st theme.Styles, v []int, col color.Color) bigText {
	c := make([]color.Color, len(v))
	colon := col
	if m.ed.on {
		var sel int
		v, sel = m.ed.digits()
		colon = st.Gray[3] // двоеточия не мигают
		for i := range c {
			c[i] = st.Gray[3]
		}
		if sel >= 0 {
			c[sel] = st.Blink(m.now, m.ed.picked)
		}
	} else {
		for i := range c {
			c[i] = col
		}
	}
	b := bigText{scale: TimeScale, bold: true}
	for i := range v {
		if i > 0 {
			b.parts = append(b.parts, bigPart{":", colon})
		}
		b.parts = append(b.parts, bigPart{two(v[i]), c[i]})
	}
	return b
}

// panel — верх экрана со списком: крупное табло и то, что вокруг него.
type panel struct {
	top   string  // строка над табло обычным шрифтом (дни недели); "" — нет
	board bigText // табло
	label bigText // крупная подпись под табло (состояние секундомера); без parts — нет
	below string  // строка под табло обычным шрифтом (кнопки состояний); "" — нет
}

// plain — крупный текст обычным шрифтом, с теми же цветами кусков.
func (b bigText) plain() string {
	var s strings.Builder
	for _, p := range b.parts {
		s.WriteString(lipgloss.NewStyle().Foreground(p.c).Render(p.text))
	}
	return s.String()
}

// listScreen — верх p (табло и то, что вокруг), линия, под ней список
// items (sel — выбранная строка, empty — подпись пустого списка). Пока
// зажата h — подсказки на месте списка.
func (m model) listScreen(st theme.Styles, w, h int, p panel, items []item, sel int, empty string) (string, []bigText) {
	var rows []string
	center := func(s string) string { return lipgloss.PlaceHorizontal(w, lipgloss.Center, s) }
	errLine := func(s string) string { return center(lipgloss.NewStyle().Foreground(st.Color(theme.Error)).Render(s)) }
	switch {
	case m.gridShown():
		rows = strings.Split(center(lipgloss.JoinVertical(lipgloss.Left, st.HintGrid(m.hints(), w)...)), "\n")
		sel = -1
	case m.err != "":
		rows = append(rows, errLine(m.err))
	case len(items) == 0:
		rows = append(rows, center(st.Dim.Render(empty)))
	default:
		rows = m.listRows(st, w, items, sel)
	}
	if m.actErr != "" && !m.gridShown() {
		rows = append(rows, errLine(m.actErr))
	}

	// Верх: пустая строка, [строка над табло, пустая], табло, пустая,
	// [крупная подпись, пустая], [строка под табло, пустая], линия.
	head := []string{""}
	if p.top != "" {
		head = append(head, center(p.top), "")
	}
	head = append(head, center(theme.Reserve(0, p.board.text(), p.board.scale)), "")
	big := []bigText{p.board}
	if len(p.label.parts) > 0 {
		head = append(head, center(theme.Reserve(1, p.label.text(), p.label.scale)), "")
		big = append(big, p.label)
	}
	if p.below != "" {
		head = append(head, center(p.below), "")
	}
	top := lipgloss.JoinVertical(lipgloss.Left, head...)
	listH := h - lipgloss.Height(top) - 1 // и линия

	if theme.SizedWidth(p.board.text(), p.board.scale) > w || listH < 1 {
		// Тесно для крупного — всё обычным шрифтом.
		var plain []string
		if p.top != "" {
			plain = append(plain, p.top)
		}
		plain = append(plain, p.board.plain())
		if len(p.label.parts) > 0 {
			plain = append(plain, p.label.plain())
		}
		if p.below != "" {
			plain = append(plain, p.below)
		}
		return lipgloss.JoinVertical(lipgloss.Center, append(append(plain, ""), rows...)...), nil
	}
	rows = m.scrolled(st, rows, items, sel, listH)
	// Табло всегда на одном месте: блок занимает всю высоту h, а список
	// растёт вниз. Иначе табло прыгало бы при каждой новой строке.
	// Линия — во всю ширину, рамка стыкует её с собой.
	body := lipgloss.JoinVertical(lipgloss.Left,
		top,
		st.FrameLine(w),
		lipgloss.JoinVertical(lipgloss.Left, rows...),
	)
	body = lipgloss.PlaceVertical(h, lipgloss.Top, body)
	return body, big
}

// buttons — ряд кнопок-индикаторов: все состояния states с подписями
// labels, текущее — cur (если нет ни одного текущего — все тусклые).
func buttons(st theme.Styles, states []theme.State, labels []string, cur int) string {
	parts := make([]string, len(states))
	for i := range states {
		parts[i] = st.Button(states[i], labels[i], i == cur)
	}
	return strings.Join(parts, " ")
}

// window — какие строки списка показать, если все не влезают в n: с from
// до to, так чтобы выбранная была видна. Когда не влезают, две строки
// уходят под указатели «↑ ещё» и «↓ ещё».
func window(total, sel, n int) (from, to int) {
	if total <= n {
		return 0, total
	}
	shown := max(n-2, 1)
	from = min(max(sel-shown/2, 0), total-shown)
	return from, from + shown
}

// scrolled — строки списка, которые влезают в n, с указателями сверху и
// снизу: сколько строк скрыто («↑ 3 more»). Заголовки групп не считаются.
func (m model) scrolled(st theme.Styles, rows []string, items []item, sel, n int) []string {
	from, to := window(len(rows), sel, n)
	if from == 0 && to == len(rows) {
		return rows
	}
	hidden := func(a, b int) int {
		c := 0
		for i := a; i < b; i++ {
			if i >= len(items) || items[i].header == "" {
				c++
			}
		}
		return c
	}
	more := func(arrow string, c int) string {
		if c == 0 {
			return ""
		}
		return st.Dim.Render("  " + arrow + " " + strconv.Itoa(c) + " more")
	}
	out := append([]string{more("↑", hidden(0, from))}, rows[from:to]...)
	return append(out, more("↓", hidden(to, len(rows))))
}

// listRows — строки списка во всю ширину w, прижаты влево: курсор, имя,
// глиф, info. У выбранной строки фон идёт до правого края.
func (m model) listRows(st theme.Styles, w int, items []item, sel int) []string {
	nameW := 0 // ширина колонки имён
	for _, it := range items {
		if it.header != "" {
			continue
		}
		nameW = max(nameW, lipgloss.Width(it.name))
		if m.name.on && m.name.id == it.id {
			nameW = max(nameW, lipgloss.Width(string(m.name.text))+1) // +1 — место ввода
		}
	}
	rows := make([]string, len(items))
	for i, it := range items {
		if it.header != "" {
			rows[i] = "  " + st.Header.Render(strings.TrimSpace(it.header))
			continue
		}
		on := i == sel && !m.ed.on
		text, glyph, cursor := st.Row, lipgloss.NewStyle().Foreground(it.color), lipgloss.NewStyle()
		if on {
			bg := st.Tint[it.state]
			text, glyph, cursor = st.Highlight(it.state), glyph.Background(bg), st.Cursor.Background(bg)
		}

		var b strings.Builder
		if on {
			b.WriteString(cursor.Render(theme.GlyphCursor + " "))
		} else {
			b.WriteString("  ")
		}
		if nameW > 0 {
			name := text.Render(it.name)
			width := lipgloss.Width(it.name)
			if m.name.on && m.name.id == it.id {
				typed := string(m.name.text)
				caret := text.Foreground(st.Blink(m.now, m.name.picked)).Render(theme.GlyphCaret)
				name, width = text.Render(typed)+caret, lipgloss.Width(typed)+1
			}
			b.WriteString(name + text.Render(strings.Repeat(" ", nameW-width+2)))
		}
		b.WriteString(glyph.Render(theme.Glyph(it.state)))
		b.WriteString(text.Render(" " + it.info))
		if on && m.asking(it.id) {
			b.WriteString(text.Render(" ") + m.deleteChip())
		}

		row := b.String()
		if pad := w - lipgloss.Width(row); pad > 0 {
			if on {
				row += text.Render(strings.Repeat(" ", pad))
			} else {
				row += strings.Repeat(" ", pad)
			}
		}
		rows[i] = row
	}
	return rows
}

// moveSel — выбор на соседнюю строку (↑/↓) в списке ids.
func moveSel(ids []uint32, cur uint32, k string) uint32 {
	i := -1
	for j, id := range ids {
		if id == cur {
			i = j
		}
	}
	if i < 0 {
		return cur
	}
	d := 1
	if k == "up" {
		d = -1
	}
	return ids[min(max(i+d, 0), len(ids)-1)]
}

// editKey — клавиши редактора табло.
func (m model) editKey(k string) (tea.Model, tea.Cmd) {
	switch k {
	case "left":
		m.ed.move(-1)
	case "right":
		m.ed.move(+1)
	case "up":
		m.ed.step(+1)
	case "down":
		m.ed.step(-1)
	case "backspace", "esc":
		m.ed = editor{}
	case "enter":
		if m.scr == scrCalendar {
			return m.saveEventTime()
		}
		save := m.saveTimer
		if m.scr == scrAlarm {
			save = m.saveAlarm
		}
		f := save(m.ed)
		if f == nil {
			return m, nil // например, нулевой таймер не создаём
		}
		m.ed = editor{}
		mm, cmd := m.repaint()
		return mm, tea.Batch(cmd, m.act(f))
	default:
		if len(k) == 1 && k[0] >= '0' && k[0] <= '9' {
			m.ed.digit(int(k[0] - '0'))
		}
	}
	return m.repaint()
}

// canAdd — можно ли создавать новое: служба на связи.
func (m model) canAdd() bool { return m.client != nil && m.err == "" }

// hints — подсказки клавиш текущего экрана (показываются, пока зажата h).
func (m model) hints() []theme.KeyHint {
	if m.set.on {
		return m.settingsHints()
	}
	if m.confirm != (question{}) {
		return confirmHints()
	}
	nav := []theme.KeyHint{{Key: "←→ 1-5", Do: "screens"}, {Key: "q", Do: "quit"}}
	if m.scr == scrTime {
		return []theme.KeyHint{nav[0], {Key: "f", Do: "settings"}, {Key: "d", Do: "compact"}, nav[1]}
	}
	if m.scr == scrCalendar && !m.cal.menu && m.cal.list == noList {
		if m.cal.picking {
			return m.calendarHints() // стрелки заняты днями
		}
		return append(m.calendarHints(), nav...)
	}
	if !m.scr.isList() && m.scr != scrCalendar {
		return nav
	}
	if m.name.on {
		return []theme.KeyHint{{Key: "enter", Do: "save"}, {Key: "esc", Do: "cancel"}, {Key: "ctrl+⌫", Do: "clear"}}
	}
	if m.ed.on {
		verb := "create"
		if m.ed.id != 0 {
			verb = "save"
		}
		if m.ed.onSwitch() {
			return []theme.KeyHint{{Key: "←→", Do: "field"}, {Key: "↑", Do: "on"}, {Key: "↓", Do: "off"}, {Key: "enter", Do: verb}, {Key: "⌫", Do: "cancel"}}
		}
		return []theme.KeyHint{{Key: "←→", Do: "field"}, {Key: "↑↓", Do: "value"}, {Key: "0-9", Do: "type"}, {Key: "enter", Do: verb}, {Key: "⌫", Do: "cancel"}}
	}
	var h []theme.KeyHint
	switch m.scr {
	case scrTimer:
		h = m.timerHints()
	case scrAlarm:
		h = m.alarmHints()
	case scrStopwatch:
		h = m.watchHints()
	case scrCalendar:
		if m.cal.list != noList {
			return m.listHints()
		}
		return m.menuHints() // меню дня: стрелки заняты, выход — esc
	}
	if m.listLen() > 1 {
		h = append(h, theme.KeyHint{Key: "alt+↑↓", Do: "move"})
	}
	return append(h, nav...)
}

// isList — экран со списком (табло сверху, список снизу).
func (s screen) isList() bool { return s == scrTimer || s == scrAlarm || s == scrStopwatch }

// renameOn — команда службе «новое имя» для текущего экрана.
func (m model) renameOn(id uint32, name string) func(*clock.Client) (uint32, error) {
	switch m.scr {
	case scrAlarm:
		return func(c *clock.Client) (uint32, error) { return 0, c.RenameAlarm(id, name) }
	case scrStopwatch:
		return func(c *clock.Client) (uint32, error) { return 0, c.RenameStopwatch(id, name) }
	case scrCalendar:
		return func(c *clock.Client) (uint32, error) { return 0, c.RenameEvent(id, name) }
	}
	return func(c *clock.Client) (uint32, error) { return 0, c.Rename(id, name) }
}

// moveKey — alt+↑/↓: сдвинуть выбранную строку списка. Порядок хранит
// служба; выбор остаётся на той же строке и едет вместе с ней.
func (m model) moveKey(k string) tea.Cmd {
	d := 1
	if k == "alt+up" {
		d = -1
	}
	switch m.scr {
	case scrTimer:
		if id := m.sel; m.selected() >= 0 {
			return m.act(func(c *clock.Client) (uint32, error) { return 0, c.MoveTimer(id, d) })
		}
	case scrAlarm:
		if id := m.alarmSel; m.selectedAlarm() >= 0 {
			return m.act(func(c *clock.Client) (uint32, error) { return 0, c.MoveAlarm(id, d) })
		}
	case scrStopwatch:
		if id := m.watchSel; m.selectedWatch() >= 0 {
			return m.act(func(c *clock.Client) (uint32, error) { return 0, c.MoveStopwatch(id, d) })
		}
	}
	return nil
}

// listLen — сколько строк в списке текущего экрана.
func (m model) listLen() int {
	switch m.scr {
	case scrTimer:
		return len(m.timers)
	case scrAlarm:
		return len(m.alarms)
	case scrStopwatch:
		return len(m.watches)
	}
	return 0
}
