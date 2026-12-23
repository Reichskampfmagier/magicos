package main

import (
	_ "embed"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"magicos/internal/theme"
)

// Форматирование Markdown. Знаки (**, #…) в read не видны, в write видны
// только там, где курсор или выделение. Ставятся клавишами:
//
//   - Ctrl+B — обычный → жирный → курсив → обычный;
//   - Alt+↑/↓ — заголовок крупнее и мельче;
//   - Ctrl+Shift+B — меню со всеми типами и сбросом.
//
// Действуют на выделенное, без выделения — на слово под курсором. Разбор и
// правка текста — в Neovim (format.lua), здесь — клавиши и меню.

//go:embed format.lua
var formatLua string

// formatItem — пункт меню: буква, имя и тип в format.lua.
type formatItem struct{ key, name, kind string }

var formatItems = []formatItem{
	{"b", "bold", "b"}, {"i", "italic", "i"}, {"s", "strike", "s"},
	{"h", "highlight", "h"}, {"c", "code", "c"}, {"x", "clear", "clear"},
}

// formatMenu — меню Ctrl+Shift+B: открыто ли, пункт под курсором и какие
// типы стоят на всём выделенном.
type formatMenu struct {
	open bool
	sel  int
	on   map[string]bool
}

// nvimFormatMsg — типы на выделенном (format.lua, notify).
type nvimFormatMsg map[string]bool

// formatKey — сочетание форматирования k в редакторе; ok — разобрано. В
// read и без файла форматировать нечего.
func (m model) formatKey(msg tea.KeyPressMsg, k string) (model, tea.Cmd, bool) {
	if k != "ctrl+b" && k != "ctrl+shift+b" && k != "alt+up" && k != "alt+down" {
		return m, nil, false
	}
	if m.scr != nil && m.scr.cmdLineOn() {
		return m, nil, false
	}
	switch {
	case !m.set.Write && k == "ctrl+b":
		return m, nil, false // read: у Neovim это — страница вверх
	case !m.set.Write || m.file == "" || m.ed == nil || m.nvimDown:
	case k == "ctrl+shift+b":
		m.format = formatMenu{open: true}
		m.help = false
		m.ed.lua("lagezentrum_format_state()")
	default:
		m, cmd := m.toNvim(msg)
		return m, cmd, true
	}
	return m, nil, true
}

// formatMenuKey — клавиша при открытом меню. После выбора оно не
// закрывается: можно поставить несколько типов и сразу видеть текст.
func (m model) formatMenuKey(k string) (model, tea.Cmd) {
	n := len(formatItems)
	switch k {
	case "esc", "backspace", "ctrl+shift+b":
		m.format.open = false
	case "up":
		m.format.sel = (m.format.sel + n - 1) % n
	case "down":
		m.format.sel = (m.format.sel + 1) % n
	case "enter":
		m.applyFormat(m.format.sel)
	default:
		for i, it := range formatItems {
			if k == it.key {
				m.format.sel = i
				m.applyFormat(i)
			}
		}
	}
	return m, nil
}

func (m model) applyFormat(i int) {
	if m.scr != nil {
		m.scr.clearMessages()
	}
	if m.ed != nil {
		m.ed.lua("lagezentrum_format(...)", formatItems[i].kind)
	}
}

// formatHints — подсказки при открытом меню.
func formatHints() []theme.KeyHint {
	return []theme.KeyHint{{Key: "↑↓", Do: "move"}, {Key: "enter", Do: "toggle"}, {Key: "esc", Do: "close"}}
}

// formatOverlay — меню поверх строк редактора: под строкой с курсором, не
// влезло — над ней.
func (m model) formatOverlay(st theme.Styles, l layout, rows []string) []string {
	items := make([]winItem, len(formatItems))
	for i, it := range formatItems {
		items[i] = winItem{key: it.key, name: it.name, on: m.format.on[it.kind], plain: it.kind == "clear"}
	}
	box := winBox(st, "format", items, m.format.sel)
	x, y := 1, 0
	if m.scr != nil {
		x, y = l.textX-l.editX+m.scr.col, m.scr.row+1
		if y+len(box) > l.h {
			y = m.scr.row - len(box)
		}
	}
	x = max(min(x, l.editW-lipgloss.Width(box[0])-1), 1)
	y = max(min(y, l.h-len(box)), 0)
	return overlay(rows, box, x, y, l.editW)
}
