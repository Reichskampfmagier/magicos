package main

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"magicos/internal/theme"
)

// rowPx — точка терминала (пиксельная мышь) над строкой i панели.
func rowPx(m model, i int) (int, int) {
	l := m.layout()
	y0 := 1
	if l.top {
		y0 += TopH + 1
	}
	cw, ch := m.cell()
	col := 1 + l.mapW + 1 + 3
	vis := m.visibleTree(l.mapH)
	for n, r := range vis.rows {
		if r == i {
			return col*cw + cw/2, (y0+n)*ch + ch/2
		}
	}
	return -1, -1
}

func clickRow(m model, i int, mod tea.KeyMod) model {
	x, y := rowPx(m, i)
	m = upd(m, tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft, Mod: mod})
	return upd(m, tea.MouseReleaseMsg{X: x, Y: y, Button: tea.MouseLeft, Mod: mod})
}

func dragRow(m model, from, to int) model {
	x0, y0 := rowPx(m, from)
	x1, y1 := rowPx(m, to)
	m = upd(m, tea.MouseClickMsg{X: x0, Y: y0, Button: tea.MouseLeft})
	m = upd(m, tea.MouseMotionMsg{X: x1, Y: y1, Button: tea.MouseLeft})
	return upd(m, tea.MouseReleaseMsg{X: x1, Y: y1, Button: tea.MouseLeft})
}

// Подсказки: на карте — a add, в панели — a new group, без «add».
func TestHintsSplit(t *testing.T) {
	m := groupModel(t)
	has := func(m model, key, do string) bool {
		for _, h := range m.hints() {
			if h.Key == key && h.Do == do {
				return true
			}
		}
		return false
	}
	if !has(m, "a", "new group") || has(m, "a", "add") {
		t.Error("panel hints")
	}
	m = press(t, m, shiftTab)
	if !has(m, "a", "add") || has(m, "a", "new group") {
		t.Error("map hints")
	}
}

// Мышь: клик — одна строка, Ctrl — добавить и убрать, Alt — диапазон;
// клик по панели — фокус на неё.
func TestPanelMouseSelect(t *testing.T) {
	m := groupModel(t) // строки: лагерь, пала-тки, o1, o2, o3
	m = press(t, m, shiftTab)
	m = clickRow(m, 2, 0)
	if m.focus != focusObjects || m.sel != 1 || len(m.selRows()) != 1 {
		t.Fatalf("click: focus %v sel %d rows %v", m.focus, m.sel, m.selRows())
	}
	m = clickRow(m, 4, tea.ModCtrl)
	if got := strings.Join(m.selRows(), " "); got != "o:1 o:3" {
		t.Fatalf("ctrl: %s", got)
	}
	m = clickRow(m, 2, tea.ModCtrl)
	if got := strings.Join(m.selRows(), " "); got != "o:3" {
		t.Fatalf("ctrl off: %s", got)
	}
	m = clickRow(m, 0, tea.ModAlt) // от последней кликнутой (o1) до лагеря
	if got := strings.Join(m.selRows(), " "); got != "g:лагерь g:лагерь/пала-тки o:1" {
		t.Fatalf("alt: %s", got)
	}
	m = clickRow(m, 4, tea.ModAlt) // от неё же (o1) до o3
	if got := strings.Join(m.selRows(), " "); got != "o:1 o:2 o:3" {
		t.Fatalf("alt again: %s", got)
	}
	if ids := m.shownSels(); len(ids) != 3 {
		t.Errorf("shown %v", ids)
	}
	m = press(t, m, esc)
	if len(m.selRows()) != 1 {
		t.Errorf("esc: %v", m.selRows())
	}
}

// Несколько объектов: F — только общие настройки, разные — mixed, правка —
// всем одним шагом; X — все выделенные одним шагом.
func TestMultiProps(t *testing.T) {
	m := groupModel(t)
	m, _ = m.addObject(object{Kind: kindZone, Style: objStyle{Color: "red"}, Parts: [][][]lonLat{{{{30, 50}, {31, 50}, {31, 51}}}}})
	m = press(t, m, tab) // назад на панель: строки — лагерь, пала-тки, 1, 2, 3, 4(зона)
	m = clickRow(m, 2, 0)
	m = clickRow(m, 5, tea.ModCtrl)
	m = press(t, m, key('f'))
	var names []string
	for _, it := range m.propsMenuItems() {
		names = append(names, it.name+"="+it.note)
	}
	if got := strings.Join(names, " "); got != "name=— group=— = color=mixed" { // «=» — разделитель
		t.Fatalf("items %s", got)
	}
	steps := len(m.hist.undo)
	m = press(t, m, key('c'), right)
	for _, id := range []int{1, 4} {
		if c := m.cv.objs[m.objIndex(id)].Style.Color; c != m.st.Map.Draw[1].Name {
			t.Errorf("obj %d color %q", id, c)
		}
	}
	if len(m.hist.undo) != steps+1 {
		t.Errorf("steps %d", len(m.hist.undo)-steps)
	}
	m = press(t, m, esc, key('x'))
	if !sameInts(ids(m), []int{2, 3}) {
		t.Fatalf("delete: %v", ids(m))
	}
	if m = press(t, m, key('u')); len(ids(m)) != 4 {
		t.Errorf("undo: %v", ids(m))
	}
}

// Перетаскивание: объект на группу — внутрь; группа на группу — внутрь;
// выделенное — всё; в себя — нельзя. U — назад.
func TestPanelDrag(t *testing.T) {
	m := groupModel(t)
	m = press(t, m, shiftTab, tab)
	steps0 := len(m.hist.undo)
	m = dragRow(m, 4, 1) // o3 → «лагерь/пала-тки»
	if o := m.cv.objs[m.objIndex(3)]; o.Group != "лагерь/пала-тки" {
		t.Fatalf("drop object: %+v", o)
	}
	// Новая группа «склад» наверху, тащим «пала-тки» в неё.
	m = m.setCursor(treeRow{id: 1})
	m = press(t, m, key('a'))
	m = typeText(t, m, "склад")
	m = press(t, m, enter)
	rows := m.objRows()
	from, to := -1, -1
	for i, r := range rows {
		switch r.group {
		case "лагерь/пала-тки":
			from = i
		case "склад":
			to = i
		}
	}
	m = dragRow(m, from, to)
	if o := m.cv.objs[m.objIndex(3)]; o.Group != "склад/пала-тки" {
		t.Fatalf("drop group: %+v groups %v", o, m.cv.allGroups())
	}
	// В себя — нельзя.
	rows = m.objRows()
	for i, r := range rows {
		if r.group == "склад" {
			from = i
		}
		if r.group == "склад/пала-тки" {
			to = i
		}
	}
	m = dragRow(m, from, to)
	for _, g := range m.cv.allGroups() {
		if strings.HasPrefix(g, "склад/пала-тки/склад") {
			t.Fatalf("group into itself: %v", m.cv.allGroups())
		}
	}
	// Отмена — по шагу назад до начала: объект — снова без группы.
	for len(m.hist.undo) > steps0 {
		m = press(t, m, key('u'))
	}
	if o := m.cv.objs[m.objIndex(3)]; o.Group != "" {
		t.Errorf("undo: %+v", o)
	}
}

// Меню группы: in ←→ — в другую группу (не в свои), наверх; name — поле.
func TestGroupMenu(t *testing.T) {
	m := groupModel(t)
	m = m.setCursor(treeRow{id: 1})
	m = press(t, m, key('a'))
	m = typeText(t, m, "склад")
	m = press(t, m, enter)
	m = m.setCursor(treeRow{group: "лагерь"})
	m = press(t, m, key('f'))
	if m.menu != menuGroup {
		t.Fatal("no group menu")
	}
	m = press(t, m, key('i'), right) // варианты: —, склад (свои — нет)
	gs := strings.Join(m.cv.allGroups(), ",")
	if !strings.Contains(gs, "склад/лагерь") || !strings.Contains(gs, "склад/лагерь/пала-тки") {
		t.Fatalf("in: %s", gs)
	}
	m = press(t, m, left) // наверх
	if gs = strings.Join(m.cv.allGroups(), ","); !strings.Contains(gs, "лагерь/пала-тки") || strings.Contains(gs, "склад/лагерь") {
		t.Errorf("top: %s", gs)
	}
}

// Фон у курсора и выделенных строк — до края панели, как в regions и меню;
// у прочих — нет.
func TestPanelRowBackground(t *testing.T) {
	m := groupModel(t)
	m = press(t, m, shiftTab, tab)
	m = clickRow(m, 2, 0)
	m = clickRow(m, 4, tea.ModCtrl)
	bg := lipgloss.NewStyle().Background(m.st.Tint[theme.Inactive]).Render(" ")
	code := bg[:strings.Index(bg, " ")]
	rows := m.objectsTree(m.st, 10)
	for i, want := range []bool{false, false, true, false, true} {
		got := strings.Contains(rows[i], code)
		if got != want {
			t.Errorf("row %d background %v", i, got)
		}
		if want && !strings.HasSuffix(ansi.Strip(rows[i]), " ") || lipgloss.Width(rows[i]) != ObjectsW && want {
			t.Errorf("row %d width %d", i, lipgloss.Width(rows[i]))
		}
	}
}
