package main

import (
	"slices"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"magicos/internal/layouts"
	"magicos/internal/theme"
)

// Пункт keyboard — раскладки клавиатуры, как в layouttool, только без
// переключения прямо сейчас. Справа:
//
//	 keyboard  ● En Ru
//
//	 keyboard layouts
//
//	▌ ● En  English (US)
//	  ○ Ru  Russian
//
// Первая раскладка — та, что включена при входе (зелёная). Enter делает
// раскладку первой, A — добавить (поиск по каталогу), X — убрать, потом
// Enter, alt+↑↓ — порядок.

// maxLayouts — столько раскладок помещается в круговое меню layouttool.
const maxLayouts = 4

// loadCatalog — каталог раскладок; в тестах подменяется.
var loadCatalog = layouts.LoadCatalog

// kbdForm — список раскладок.
type kbdForm struct {
	ls     []layouts.Layout
	cat    []layouts.Layout // каталог: читается при первом A
	cursor int
	ask    bool            // «remove?» у строки курсора
	add    *layouts.Picker // открыт поиск «add layout»
	msg    string
}

// defaultLayouts — раскладка по умолчанию: английская (US).
func defaultLayouts() []layouts.Layout {
	return []layouts.Layout{{Layout: "us", Short: "en", Desc: "English (US)"}}
}

// kbdValue — значение пункта: короткие подписи через пробел.
func kbdValue(ls []layouts.Layout) string {
	var s []string
	for _, l := range ls {
		s = append(s, l.Label())
	}
	return strings.Join(s, " ")
}

// found — что подходит под поиск сейчас.
func (f *kbdForm) found() []layouts.Layout { return f.add.Candidates(f.cat, f.ls) }

// kbdKey — клавиша в пункте keyboard (поиск открыт или нет).
func (m model) kbdKey(msg tea.KeyPressMsg, k string) (tea.Model, tea.Cmd) {
	f := &m.kbd
	if f.add != nil { // буквы — в поле поиска
		l, picked, done := f.add.Key(msg, k, f.found())
		if picked {
			f.ls = append(f.ls, l)
			f.cursor = len(f.ls) - 1
		}
		if done {
			f.add = nil
		}
		m.value[itemKeyboard] = kbdValue(f.ls)
		return m, nil
	}
	if k == "backspace" {
		k = "esc"
	}
	f.msg = ""
	// «remove?» подтверждает только Enter; повторное X ничего не меняет.
	if f.ask {
		switch k {
		case "x":
			return m, nil
		case "enter":
			f.ls = slices.Delete(f.ls, f.cursor, f.cursor+1)
			f.cursor = min(f.cursor, len(f.ls)-1)
			m.value[itemKeyboard] = kbdValue(f.ls)
		}
		f.ask = false
		return m, nil
	}
	switch k {
	case "esc", "left", "q":
		m.inside = false
	case "h":
		m.help = !m.help || m.releases
	case "up", "k":
		f.cursor = max(f.cursor-1, 0)
	case "down", "j":
		f.cursor = min(f.cursor+1, len(f.ls)-1)
	case "enter":
		if f.cursor > 0 { // первой — та, что при входе
			l := f.ls[f.cursor]
			f.ls = slices.Insert(slices.Delete(f.ls, f.cursor, f.cursor+1), 0, l)
			f.cursor = 0
		}
	case "x":
		if len(f.ls) > 1 {
			f.ask = true
		}
	case "a":
		if len(f.ls) >= maxLayouts {
			f.msg = "radial menu fits " + strconv.Itoa(maxLayouts) + " layouts"
			return m, nil
		}
		if f.cat == nil {
			cat, err := loadCatalog()
			if err != nil || len(cat) == 0 {
				f.msg = "no layout catalog"
				return m, nil
			}
			f.cat = cat
		}
		f.add = layouts.NewPicker(time.Now())
	case "alt+up", "alt+down":
		j := f.cursor - 1
		if k == "alt+down" {
			j = f.cursor + 1
		}
		if j >= 0 && j < len(f.ls) {
			f.ls[f.cursor], f.ls[j] = f.ls[j], f.ls[f.cursor]
			f.cursor = j
		}
	}
	m.value[itemKeyboard] = kbdValue(f.ls)
	return m, nil
}

// kbdLines — правая часть у keyboard шириной w.
func (m model) kbdLines(w int) []string {
	st, f := m.st, &m.kbd
	if m.inside && f.add != nil { // поиск — на месте заголовка
		line := lipgloss.NewStyle().Foreground(st.Line)
		head := line.Render("─ ") + st.Selected.Render("add layout") + " "
		head += line.Render(strings.Repeat("─", max(w-lipgloss.Width(head), 0)))
		return append([]string{head}, f.add.Lines(st, m.now, w, f.found())...)
	}
	out := append(m.itemHead(itemKeyboard, w), "")
	lw := layouts.LabelW(f.ls)
	for i, l := range f.ls {
		state := theme.Inactive
		if i == 0 {
			state = theme.Active // включена при входе
		}
		cur := m.inside && i == f.cursor
		if cur && f.ask {
			q := " " + st.Chip(theme.Error, "remove?")
			out = append(out, layouts.Row(st, l, state, lw, w-lipgloss.Width(q), true)+q)
			continue
		}
		out = append(out, layouts.Row(st, l, state, lw, w, cur))
	}
	if m.inside {
		note := st.Dim.Render(trunc("green — on after login", w-2))
		if f.msg != "" {
			note = st.Error.Render(trunc(theme.GlyphError+" "+f.msg, w-2))
		}
		out = append(out, "", " "+note)
	}
	return out
}

// kbdHints — подсказки клавиш в пункте keyboard.
func (m model) kbdHints() []theme.KeyHint {
	f := &m.kbd
	switch {
	case f.add != nil:
		return []theme.KeyHint{{Key: "↑↓", Do: "select"}, {Key: "enter", Do: "add"}, {Key: "esc", Do: "cancel"}}
	case f.ask:
		return []theme.KeyHint{{Key: "enter", Do: "remove"}, {Key: "esc", Do: "cancel"}}
	}
	h := []theme.KeyHint{{Key: "↑↓", Do: "move"}}
	if f.cursor > 0 {
		h = append(h, theme.KeyHint{Key: "enter", Do: "first"})
	}
	if len(f.ls) < maxLayouts {
		h = append(h, theme.KeyHint{Key: "a", Do: "add"})
	}
	if len(f.ls) > 1 {
		h = append(h, theme.KeyHint{Key: "x", Do: "remove"}, theme.KeyHint{Key: "alt+↑↓", Do: "order"})
	}
	return append(h, theme.KeyHint{Key: "esc", Do: "back"})
}
