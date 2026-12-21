package main

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"magicos/internal/theme"
)

// Меню Alt+V — какие панели видны, как меню V в map: ↑↓ — выбрать пункт,
// Enter — переключить выбранный, стрелка пункта — сразу (← — дерево, →
// достанется правой панели, когда она появится). Меню после выбора не
// закрывается: результат виден сразу; закрывает Esc или Backspace.

// panelItem — пункт меню: стрелка, которая его переключает, и имя.
type panelItem struct{ key, arrow, name string }

var panelItems = []panelItem{{"left", "←", "files"}}

// menuKey — клавиша при открытом меню.
func (m model) menuKey(k string) (model, tea.Cmd) {
	switch k {
	case "esc", "backspace":
		m.menu = false
	case "up":
		m.menuSel = (m.menuSel + len(panelItems) - 1) % len(panelItems)
	case "down":
		m.menuSel = (m.menuSel + 1) % len(panelItems)
	case "enter":
		return m.togglePanel(m.menuSel)
	default:
		for i, it := range panelItems {
			if k == it.key {
				return m.togglePanel(i)
			}
		}
	}
	return m, nil
}

// togglePanel — спрятать или показать панель пункта i; выбор запоминается.
func (m model) togglePanel(i int) (model, tea.Cmd) {
	m.menuSel = i
	m.set.HideTree = !m.set.HideTree
	m.fixFocus()
	return m, m.save()
}

// menuHints — подсказки при открытом меню.
func (m model) menuHints() []theme.KeyHint {
	keys := make([]string, len(panelItems))
	names := make([]string, len(panelItems))
	for i, it := range panelItems {
		keys[i], names[i] = it.arrow, it.name
	}
	return []theme.KeyHint{{Key: "↑↓", Do: "move"}, {Key: "enter", Do: "toggle"},
		{Key: strings.Join(keys, "/"), Do: strings.Join(names, "/")}, {Key: "esc", Do: "close"}}
}

// menuBox — открытое меню в рамке, по строке на линию.
//
//	┌─ panels ───────────┐
//	│ › ← ● files        │
//	└────────────────────┘
func (m model) menuBox(st theme.Styles) []string {
	l := m.layout()
	lines := make([]string, len(panelItems))
	inner := 0
	for i, it := range panelItems {
		on := !m.set.HideTree
		note := ""
		if on && !l.tree {
			note = "no room"
		}
		lines[i] = m.menuLine(st, it, on, note, i == m.menuSel)
		inner = max(inner, lipgloss.Width(lines[i])+1)
	}
	// Фон выбранного пункта — до рамки.
	sel := lines[m.menuSel]
	lines[m.menuSel] = sel + lipgloss.NewStyle().Background(st.Tint[theme.Inactive]).
		Render(strings.Repeat(" ", inner-lipgloss.Width(sel)))
	top := st.Tabs([]theme.Tab{{Name: "panels"}}, -1, inner)
	return strings.Split(st.Panel(inner+2, top, lines, st.FrameLine(inner)), "\n")
}

// menuLine — пункт: курсор, стрелка, глиф (● видна, ○ спрятана), имя и
// пояснение.
func (m model) menuLine(st theme.Styles, it panelItem, on bool, note string, sel bool) string {
	var bg lipgloss.Style
	mark, key, name := " ", st.Gray[2], st.Gray[1]
	if sel {
		bg = lipgloss.NewStyle().Background(st.Tint[theme.Inactive])
		mark, key, name = theme.GlyphCursor, st.Gray[3], st.Gray[3]
	}
	state := theme.Inactive
	if on {
		state = theme.Active
	}
	if note != "" {
		note = "  " + note
	}
	return bg.Render(" ") + bg.Foreground(st.Gray[3]).Render(mark+" ") + bg.Foreground(key).Render(it.arrow+" ") +
		bg.Foreground(st.Color(state)).Render(theme.Glyph(state)+" ") + bg.Foreground(name).Render(it.name) +
		bg.Foreground(st.Gray[0]).Render(note)
}

// winItem — пункт окна-меню: буква, имя, включён (●) или нет (○). Пункт-
// действие (plain) — без глифа: состояния у него нет.
type winItem struct {
	key, name string
	on        bool
	plain     bool
}

// winBox — меню окном в рамке с заголовком, как в map:
//
//	┌─ sort ──────┐
//	│ › n ● name  │
//	└─────────────┘
func winBox(st theme.Styles, title string, items []winItem, sel int) []string {
	lines := make([]string, len(items))
	inner := lipgloss.Width(title) + 4
	for i, it := range items {
		lines[i] = winLine(st, it, i == sel)
		inner = max(inner, lipgloss.Width(lines[i])+1)
	}
	if sel >= 0 && sel < len(lines) { // фон выбранного пункта — до рамки
		lines[sel] += lipgloss.NewStyle().Background(st.Tint[theme.Inactive]).
			Render(strings.Repeat(" ", inner-lipgloss.Width(lines[sel])))
	}
	top := st.Tabs([]theme.Tab{{Name: title}}, -1, inner)
	return strings.Split(st.Panel(inner+2, top, lines, st.FrameLine(inner)), "\n")
}

// winLine — пункт окна-меню: курсор, буква, глиф, имя (как menuLine в map).
func winLine(st theme.Styles, it winItem, sel bool) string {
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
	glyph := bg.Foreground(st.Color(state)).Render(theme.Glyph(state) + " ")
	if it.plain {
		glyph = ""
	}
	return bg.Render(" ") + bg.Foreground(st.Gray[3]).Render(mark+" ") + bg.Foreground(key).Render(it.key+" ") +
		glyph + bg.Foreground(name).Render(it.name)
}
