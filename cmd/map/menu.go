package main

import (
	"image/color"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"magicos/internal/theme"
)

// Меню (CLAUDE.md): клавиша открывает список поверх карты, ↑↓ — выбрать
// пункт, Enter — выполнить выбранный, буква пункта — сразу (с Shift —
// тоже), Esc или Backspace — закрыть. Буква пункта действует только
// внутри своего меню.

type menuKind int

const (
	menuNone   menuKind = iota
	menuPanels          // V: какие панели видны
	menuNames           // N: какие подписи видны
	menuMarks           // B: быстрые метки (marks.go)
	menuKeys            // P: ключи источников снимков (keysmenu.go)
	menuCanvas          // C: холсты (canvasmenu.go)
	menuAdd             // A: добавить point · line · zone (draw.go)
	menuProps           // F: свойства выбранного объекта (props.go)
	menuSort            // S в objects: сортировка (groups.go)
	menuGroup           // F на группе: имя, в какую группу (groups.go)
)

// menuItem — пункт меню: буква, имя, состояние (глиф ● или ○) и пояснение;
// field — имя сейчас вводится (с кареткой), ask — вопрос у строки.
type menuItem struct {
	key, name string
	on        bool
	note      string
	field     bool
	picked    time.Time // когда выбрано поле: каретка сразу гаснет
	ask       string
	err       bool        // пояснение — ошибка (коралловым)
	noteFg    color.Color // свой цвет пояснения (цвет объекта); nil — обычный
	sep       bool        // разделитель: линия, курсор его пропускает
}

// menuTitle — подпись меню в его рамке.
func (m model) menuTitle() string {
	switch m.menu {
	case menuNames:
		return "show"
	case menuMarks:
		return "marks"
	case menuKeys:
		return "keys"
	case menuCanvas:
		return m.canvasTitle()
	case menuAdd:
		return "add"
	case menuProps:
		return m.propsTitle()
	case menuSort:
		return "sort"
	case menuGroup:
		return baseName(m.curGroup())
	}
	return "panels"
}

// menuItems — пункты открытого меню.
func (m model) menuItems() []menuItem {
	switch m.menu {
	case menuPanels:
		l := m.layout()
		out := make([]menuItem, len(panelItems))
		for i, it := range panelItems {
			on := m.on(it.p)
			note := ""
			switch {
			case on && !l.visible(it.p):
				note = "no room"
			}
			out[i] = menuItem{key: it.key, name: it.name, on: on, note: note}
		}
		return out
	case menuNames:
		on := m.set.namesShown()
		out := make([]menuItem, nNames)
		for i, g := range nameGroups {
			out[i] = menuItem{key: g.key, name: g.name, on: on[i]}
		}
		return out
	case menuMarks:
		return m.marksItems()
	case menuKeys:
		return m.keysItems()
	case menuCanvas:
		return m.canvasMenuItems()
	case menuAdd:
		return m.addMenuItems()
	case menuProps:
		return m.propsMenuItems()
	case menuSort:
		return m.sortItems()
	case menuGroup:
		return m.groupMenuItems()
	}
	return nil
}

// openMenu — открыть меню k, курсор — на текущем (у выбора) или первом.
func (m model) openMenu(k menuKind) model {
	m.menu, m.menuSel, m.help, m.mk, m.ky, m.cvu, m.pr = k, 0, false, markUI{}, keysUI{}, canvasUI{}, propsUI{}
	return m
}

// menuKey — клавиша при открытом меню.
func (m model) menuKey(k string) (tea.Model, tea.Cmd) {
	items := m.menuItems()
	switch k {
	case "q":
		return m, tea.Quit
	case "esc", "backspace":
		m.menu = menuNone
		return m, nil
	case "up", "k", "down", "j": // разделители — мимо
		d := 1
		if k == "up" || k == "k" {
			d = len(items) - 1
		}
		for range items {
			m.menuSel = (m.menuSel + d) % len(items)
			if !items[m.menuSel].sep {
				break
			}
		}
		return m, nil
	case "enter":
		return m.choose(m.menuSel)
	}
	for i, it := range items {
		if k == it.key || k == "shift+"+it.key {
			return m.choose(i)
		}
	}
	return m, nil
}

// choose — выполнить пункт i открытого меню. Меню остаётся открытым:
// можно поменять ещё что-то и сразу видеть результат; закрывает Esc.
func (m model) choose(i int) (tea.Model, tea.Cmd) {
	m.menuSel = i
	switch m.menu {
	case menuPanels:
		return m.togglePanel(panelItems[i].p)
	case menuSort:
		return m.setSort(i)
	case menuAdd: // действие — меню закрывается
		return m.startAdd(addItems[i].kind)
	case menuNames:
		m.set.toggleNames(i) // кадр перерисуется: группы — в его ключе
		if hidesTiles(i) {
			m.tiles.restyle()
		}
		set := m.set
		m, cmd := m.syncFrame()
		return m, tea.Batch(cmd, func() tea.Msg { return savedMsg{set.save()} })
	}
	return m, nil
}

// setEmph — новый акцент: тайлы перерисуются в фоне и заменят прежние на
// месте; выбор запоминается.
func (m model) setEmph(i int) (model, tea.Cmd) {
	if i == m.emph {
		return m, nil
	}
	m.emph = i
	m.set.Emph = i
	m.tiles.restyle()
	set := m.set
	return m, func() tea.Msg { return savedMsg{set.save()} }
}

// menuHints — подсказки при открытом меню.
func (m model) menuHints() []theme.KeyHint {
	if m.menu == menuMarks {
		return m.marksHints()
	}
	if m.menu == menuKeys {
		return m.keysHints()
	}
	if m.menu == menuCanvas {
		return m.canvasHints()
	}
	if m.menu == menuProps {
		return m.propsHints()
	}
	var keys, names []string
	for _, it := range m.menuItems() {
		keys, names = append(keys, it.key), append(names, it.name)
	}
	do := "toggle"
	return []theme.KeyHint{{Key: "↑↓", Do: "move"}, {Key: "enter", Do: do},
		{Key: strings.Join(keys, "/"), Do: strings.Join(names, "/")}, {Key: "esc", Do: "close"}}
}

// menuCursor — выбранная строка открытого меню.
func (m model) menuCursor() int {
	if m.menu == menuCanvas {
		return m.canvasMenuSel()
	}
	return m.menuSel
}

// menuBox — открытое меню в рамке.
//
//	┌─ panels ──────────┐
//	│ › o ● objects     │
//	└───────────────────┘
func (m model) menuBox(st theme.Styles) []string {
	items := m.menuItems()
	lines := make([]string, len(items))
	inner := 0
	for i, it := range items {
		if it.sep {
			continue
		}
		lines[i] = m.menuLine(st, it, i == m.menuCursor())
		inner = max(inner, lipgloss.Width(lines[i])+1)
	}
	for i, it := range items { // разделитель — линия во всю ширину
		if it.sep {
			lines[i] = st.FrameLine(inner)
		}
	}
	// Фон выбранного пункта — до рамки.
	cur := m.menuCursor()
	sel := lines[cur]
	lines[cur] = sel + lipgloss.NewStyle().Background(st.Tint[theme.Inactive]).
		Render(strings.Repeat(" ", inner-lipgloss.Width(sel)))
	top := st.Tabs([]theme.Tab{{Name: m.menuTitle()}}, -1, inner)
	return strings.Split(st.Panel(inner+2, top, lines, st.FrameLine(inner)), "\n")
}

// menuLine — пункт: курсор, буква, глиф (● вкл или выбран, ○ нет), имя и
// пояснение.
func (m model) menuLine(st theme.Styles, it menuItem, sel bool) string {
	var bg lipgloss.Style
	mark, key, name := " ", st.Gray[2], st.Gray[1]
	if sel {
		bg = lipgloss.NewStyle().Background(st.Tint[theme.Inactive])
		mark, key, name = theme.GlyphCursor, st.Gray[3], st.Gray[3]
	}
	state := theme.Inactive
	if it.on {
		state = theme.Active
	}
	note := ""
	if it.note != "" {
		note = "  " + it.note
	}
	fg := func(c color.Color) lipgloss.Style { return bg.Foreground(c) }
	noteStyle := fg(st.Gray[0])
	switch {
	case it.err:
		noteStyle = fg(st.Color(theme.Error))
	case it.noteFg != nil:
		noteStyle = fg(it.noteFg)
	}
	text := fg(name).Render(it.name)
	if it.field {
		text += fg(st.Blink(m.now, it.picked)).Render(theme.GlyphCaret)
	}
	if it.ask != "" {
		return bg.Render(" ") + fg(st.Gray[3]).Render(mark+" ") + fg(key).Render(it.key+" ") +
			fg(st.Color(state)).Render(theme.Glyph(state)+" ") + text + bg.Render("  ") + st.Chip(theme.Inactive, it.ask)
	}
	return bg.Render(" ") + fg(st.Gray[3]).Render(mark+" ") + fg(key).Render(it.key+" ") +
		fg(st.Color(state)).Render(theme.Glyph(state)+" ") + text + noteStyle.Render(note)
}
