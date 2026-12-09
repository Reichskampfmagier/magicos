package main

import (
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"magicos/internal/theme"
)

// Переключатель в верхнем блоке: R — секция mode, E — emphasis. ←→ меняют
// значение выбранной строки сразу, ↑↓ — строка (у mode: режим, потом
// источник снимков). Esc, Enter или Backspace — выйти; любая другая
// клавиша выходит и работает как обычно. Секции не видно (верхний блок
// спрятан или не влез) — те же строки в окне поверх карты.

// imageryNames — источники снимков: строка source секции mode.
var imageryNames = []string{"esri", "sentinel"}

// picker — что выбирается сейчас.
type picker struct {
	on  bool
	sec section // secMode или secEmph
	row int     // номер строки выбора (pickLines): 0 — значение, 1 — источник (mode) или clouds (image)
}

// pickRows — сколько строк выбора у секции.
func (m model) pickRows(s section) int { return len(m.pickLines(s)) }

// openPick — выбор в секции s; уже в ней — ничего не меняется.
func (m model) openPick(s section) model {
	if m.pick.on && m.pick.sec == s || m.pickRows(s) == 0 { // выбирать нечего
		return m
	}
	m.pick, m.help = picker{on: true, sec: s}, false
	return m
}

// pickKey — клавиша при открытом выборе; false — выбор закрыт, клавиша
// работает как обычно.
func (m model) pickKey(k string) (model, tea.Cmd, bool) {
	p := m.pick
	switch k {
	case "esc", "enter", "backspace":
		m.pick = picker{}
		return m, nil, true
	case "r":
		return m.openPick(secMode), nil, true
	case "e":
		return m.openPick(secEmph), nil, true
	case "s":
		return m.openPick(secImage), nil, true
	case "up":
		m.pick.row = max(p.row-1, 0)
		return m, nil, true
	case "down":
		m.pick.row = min(p.row+1, m.pickRows(p.sec)-1)
		return m, nil, true
	case "left", "right":
		d := 1
		if k == "left" {
			d = -1
		}
		mm, cmd := m.step(d)
		return mm, cmd, true
	}
	m.pick = picker{}
	return m, nil, false
}

// step — значение выбранной строки на d вперёд или назад, по кругу.
func (m model) step(d int) (model, tea.Cmd) {
	wrap := func(i, n int) int { return ((i+d)%n + n) % n }
	switch {
	case m.pick.sec == secImage && m.pick.row == 0:
		return m.stepS2Date(d), nil
	case m.pick.sec == secImage:
		return m.setCloudMax(m.cloudMax() + d*CloudStep)
	case m.pick.sec == secEmph:
		return m.setEmph(wrap(m.emph, len(emphNames)))
	case m.pick.row == 0:
		return m.setMode(wrap(m.mode, len(modeNames)))
	default:
		return m.setImagery(wrap(m.imagery, len(imageryNames)))
	}
}

// setMode — режим карты; выбор запоминается.
func (m model) setMode(i int) (model, tea.Cmd) {
	if i == m.mode {
		return m, nil
	}
	m.mode = i
	m.set.Mode = modeNames[i]
	m.tiles.restyle() // тайлы — из другого источника: перерисовать на месте
	return m, m.saveSet()
}

// setImagery — источник снимков; выбор запоминается.
func (m model) setImagery(i int) (model, tea.Cmd) {
	if i == m.imagery {
		return m, nil
	}
	m.imagery = i
	m.set.Imagery = imageryNames[i]
	m.isrc = source{}
	m.s2.at = s2At{999, 999} // сцены над точкой — спросить заново
	m.tiles.restyle()
	return m, m.saveSet()
}

// saveSet — записать настройки в фоне.
func (m model) saveSet() tea.Cmd {
	set := m.set
	return func() tea.Msg { return savedMsg{set.save()} }
}

// nameIndex — номер имени n в names; нет — def.
func nameIndex(names []string, n string, def int) int {
	if i := slices.Index(names, n); i >= 0 {
		return i
	}
	return def
}

// pickVisible — секция выбора видна в верхнем блоке.
func (m model) pickVisible(l layout) bool {
	if !l.top {
		return false
	}
	for _, sp := range l.sections {
		if sp.sec == m.pick.sec {
			return true
		}
	}
	return false
}

// pickBox — окно выбора поверх карты, когда секции не видно.
func (m model) pickBox(st theme.Styles) []string {
	lines := m.section(st, m.pick.sec, 0)
	for i := range lines {
		lines[i] = m.pickLead(m.pick.sec, i) + lines[i] + " "
	}
	inner := 0
	for _, s := range lines {
		inner = max(inner, lipgloss.Width(s))
	}
	top := st.Tabs([]theme.Tab{{Name: sectionNames[m.pick.sec]}}, -1, inner)
	return strings.Split(st.Panel(inner+2, top, lines, st.FrameLine(inner)), "\n")
}

// pickLines — на каких строках секции стоят строки выбора: у mode —
// кнопки режима и source; у image — дата и порог облачности (строка
// clouds, третья), только у Sentinel.
func (m model) pickLines(s section) []int {
	switch s {
	case secMode:
		return []int{0, 1}
	case secEmph:
		return []int{0}
	case secImage:
		if m.sentinelOn() {
			return []int{0, 2}
		}
	}
	return nil
}

// pickLead — начало строки r секции s: курсор у выбираемой строки.
func (m model) pickLead(s section, r int) string {
	if m.pick.on && m.pick.sec == s && m.pick.row < m.pickRows(s) && m.pickLines(s)[m.pick.row] == r {
		return m.st.Selected.Render(theme.GlyphCursor)
	}
	return " "
}

// pickHints — подсказки при открытом выборе.
func (m model) pickHints() []theme.KeyHint {
	h := []theme.KeyHint{{Key: "←→", Do: "change"}}
	if m.pickRows(m.pick.sec) > 1 {
		h = append(h, theme.KeyHint{Key: "↑↓", Do: "row"})
	}
	return append(h, theme.KeyHint{Key: "esc", Do: "done"})
}
