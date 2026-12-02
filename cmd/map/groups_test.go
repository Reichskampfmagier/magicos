package main

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

var (
	altUp   = tea.KeyPressMsg{Code: tea.KeyUp, Mod: tea.ModAlt}
	altDown = tea.KeyPressMsg{Code: tea.KeyDown, Mod: tea.ModAlt}
	up      = tea.KeyPressMsg{Code: tea.KeyUp}
)

func typeText(t *testing.T, m model, s string) model {
	for _, r := range s {
		m = press(t, m, key(r))
	}
	return m
}

// treeKeys — строки дерева ключами.
func treeKeys(m model) []string {
	var out []string
	for _, r := range m.objRows() {
		out = append(out, r.key())
	}
	return out
}

// groupModel — холст: три точки; в панели — группа «лагерь», в ней —
// подгруппа «палатки».
func groupModel(t *testing.T) model {
	t.Helper()
	m := drawModel(t)
	for range 3 {
		m = press(t, m, key('a'), key('p'))
	}
	m = press(t, m, tab, key('a'))
	m = typeText(t, m, "лагерь")
	m = press(t, m, enter, key('a'))
	m = typeText(t, m, "пала/тки") // «/» — не разделитель
	return press(t, m, enter)
}

// Группы: новая — внутри той, где курсор; объект — в группу через F →
// group (←→); дерево — группы, потом объекты, со вложенностью.
func TestGroupsTree(t *testing.T) {
	m := groupModel(t)
	want := []string{"g:лагерь", "g:лагерь/пала-тки", "o:1", "o:2", "o:3"}
	if got := treeKeys(m); strings.Join(got, " ") != strings.Join(want, " ") {
		t.Fatalf("tree %v", got)
	}
	// Объект 2 — в «лагерь/пала-тки»: F, G, → → (нет → лагерь → пала-тки).
	m = press(t, m, down, down, key('f'), key('g'), right, right, esc)
	o, _, _ := m.selected()
	if o.ID != 2 || o.Group != "лагерь/пала-тки" {
		t.Fatalf("group: %+v", o)
	}
	want = []string{"g:лагерь", "g:лагерь/пала-тки", "o:2", "o:1", "o:3"}
	if got := treeKeys(m); strings.Join(got, " ") != strings.Join(want, " ") {
		t.Errorf("tree %v", got)
	}
	out := ansi.Strip(m.render())
	if !strings.Contains(out, "▾ лагерь 1") || !strings.Contains(out, "▾ пала-тки 1") {
		t.Errorf("panel:\n%s", out)
	}
	// ← на группе — свернуть: содержимого нет; → — снова.
	m = m.setCursor(treeRow{group: "лагерь"})
	m = press(t, m, left)
	if got := treeKeys(m); strings.Join(got, " ") != "g:лагерь o:1 o:3" {
		t.Errorf("folded %v", got)
	}
	if m = press(t, m, right); len(treeKeys(m)) != 5 {
		t.Error("unfold")
	}
}

// Переименование группы ведёт за собой подгруппы и объекты; удаление
// группы — со всем содержимым, U — всё назад.
func TestGroupsRenameDelete(t *testing.T) {
	m := groupModel(t)
	m = press(t, m, down, down, key('f'), key('g'), right, right, esc) // объект 2 — в подгруппу
	m = m.setCursor(treeRow{group: "лагерь"})
	m = press(t, m, key('f'), key('n'), tea.KeyPressMsg{Code: tea.KeyBackspace, Mod: tea.ModCtrl})
	m = typeText(t, m, "база")
	m = press(t, m, enter, esc)
	if o := m.cv.objs[m.objIndex(2)]; o.Group != "база/пала-тки" {
		t.Fatalf("rename: %+v groups %v", o, m.cv.groups)
	}
	m = press(t, m, key('x'))
	if len(m.cv.objs) != 2 || len(m.cv.allGroups()) != 0 {
		t.Fatalf("delete: %v %v", ids(m), m.cv.allGroups())
	}
	m = press(t, m, key('u'))
	if len(m.cv.objs) != 3 || m.cv.objs[1].ID != 2 || len(m.cv.allGroups()) != 2 {
		t.Errorf("undo delete: %v %v", ids(m), m.cv.allGroups())
	}
	m = press(t, m, key('u'))
	if o := m.cv.objs[m.objIndex(2)]; o.Group != "лагерь/пала-тки" {
		t.Errorf("undo rename: %+v", o)
	}
}

// Свой порядок: Alt+↑↓ — среди соседей того же уровня; при сортировке по
// имени — нельзя; сортировка запоминается.
func TestGroupsOrderSort(t *testing.T) {
	m := groupModel(t)
	m = m.setCursor(treeRow{id: 3})
	m = press(t, m, altUp)
	if !sameInts(ids(m), []int{1, 3, 2}) {
		t.Fatalf("alt+up: %v", ids(m))
	}
	m = press(t, m, altUp, altUp) // упор
	if !sameInts(ids(m), []int{3, 1, 2}) {
		t.Fatalf("alt+up ×2: %v", ids(m))
	}
	m = press(t, m, altDown)
	if !sameInts(ids(m), []int{1, 3, 2}) {
		t.Errorf("alt+down: %v", ids(m))
	}
	m = press(t, m, key('u'))
	if !sameInts(ids(m), []int{3, 1, 2}) {
		t.Errorf("undo order: %v", ids(m))
	}
	// Группы: «пала-тки» — единственная в «лагере», двигать некуда.
	m = m.setCursor(treeRow{group: "лагерь/пала-тки"})
	steps := len(m.hist.undo)
	if m = press(t, m, altUp); len(m.hist.undo) != steps {
		t.Error("moved a lone group")
	}
	// Сортировка по имени.
	m.cv.objs[0].Name, m.cv.objs[1].Name, m.cv.objs[2].Name = "в", "а", "б"
	m = press(t, m, key('s'), key('n'), esc)
	if m.set.ObjSort != "name" {
		t.Fatalf("sort %q", m.set.ObjSort)
	}
	want := "g:лагерь g:лагерь/пала-тки o:1 o:2 o:3"
	if got := strings.Join(treeKeys(m), " "); got != want {
		t.Errorf("by name %v", got)
	}
	m = m.setCursor(treeRow{id: 3})
	if m = press(t, m, altUp); m.err == "" {
		t.Error("own order while sorted by name")
	}
}

// Группы — в файле (и пустые).
func TestGroupsFile(t *testing.T) {
	m := groupModel(t)
	m = m.flushCanvas()
	c, err := loadCanvas(m.cv.name)
	if err != nil || strings.Join(c.allGroups(), ",") != "лагерь,лагерь/пала-тки" {
		t.Errorf("%v %v", c.allGroups(), err)
	}
}
