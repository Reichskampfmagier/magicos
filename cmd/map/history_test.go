package main

import (
	"testing"

	tea "charm.land/bubbletea/v2"
)

func ids(m model) []int {
	var out []int
	if m.cv != nil {
		for _, o := range m.cv.objs {
			out = append(out, o.ID)
		}
	}
	return out
}

func sameInts(a, b []int) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

var shiftU = tea.KeyPressMsg{Code: 'U', Text: "U"}

// X удаляет выбранный, выбор — на следующий; U возвращает на то же место
// и с тем же выбором; Shift+U — снова удаляет; U отменяет и добавление.
func TestUndoRedo(t *testing.T) {
	m := drawModel(t)
	for range 3 {
		m = press(t, m, key('a'), key('p'), tea.KeyPressMsg{Code: tea.KeyRight})
	}
	m = press(t, m, tab, tea.KeyPressMsg{Code: tea.KeyUp}) // выбран второй
	if m.sel != 2 {
		t.Fatalf("sel %d", m.sel)
	}
	m = press(t, m, key('ч')) // x в русской раскладке
	if !sameInts(ids(m), []int{1, 3}) || m.sel != 3 {
		t.Fatalf("delete: %v sel %d", ids(m), m.sel)
	}
	m = press(t, m, key('г')) // u
	if !sameInts(ids(m), []int{1, 2, 3}) || m.sel != 2 {
		t.Fatalf("undo: %v sel %d", ids(m), m.sel)
	}
	m = press(t, m, shiftU)
	if !sameInts(ids(m), []int{1, 3}) || m.sel != 3 {
		t.Fatalf("redo: %v sel %d", ids(m), m.sel)
	}
	m = press(t, m, key('u'), key('u'))
	if !sameInts(ids(m), []int{1, 2}) {
		t.Fatalf("undo add: %v", ids(m))
	}
	// Новая правка — «вернуть» больше нечего (A — на карте: в панели это группа).
	m = press(t, m, shiftTab, key('a'), key('p'))
	if len(m.hist.redo) != 0 {
		t.Errorf("redo kept after a new edit")
	}
	if m = press(t, m, shiftU); !sameInts(ids(m), []int{1, 2, 4}) {
		t.Errorf("redo after edit: %v", ids(m))
	}
	if !m.cvDirty {
		t.Error("not marked for saving")
	}
}

// История ограничена, при смене холста — новая.
func TestHistoryLimit(t *testing.T) {
	m := drawModel(t)
	for range HistoryMax + 10 {
		m = press(t, m, key('a'), key('p'))
	}
	if len(m.hist.undo) != HistoryMax {
		t.Errorf("history %d", len(m.hist.undo))
	}
	c, _ := newCanvas("other")
	m, _ = m.useCanvas(c)
	if len(m.hist.undo) != 0 || len(m.hist.redo) != 0 {
		t.Error("history kept across canvases")
	}
	if m = press(t, m, key('u')); len(ids(m)) != 0 {
		t.Errorf("undo on another canvas: %v", ids(m))
	}
}

// Несколько изменений одной правкой: назад — в обратном порядке, места —
// прежние.
func TestApplyReverse(t *testing.T) {
	a, b, c := object{ID: 1}, object{ID: 2}, object{ID: 3}
	cv := &canvas{objs: []object{a, b, c}}
	b2 := object{ID: 2, Name: "b2"}
	d := object{ID: 4}
	ch := []objChange{{before: &a, at: 0}, {before: &b, after: &b2}, {after: &d, at: 1}}
	cv.apply(ch, false)
	if len(cv.objs) != 3 || cv.objs[0].Name != "b2" || cv.objs[1].ID != 4 || cv.objs[2].ID != 3 {
		t.Fatalf("forward %+v", cv.objs)
	}
	cv.apply(ch, true)
	if len(cv.objs) != 3 || cv.objs[0].ID != 1 || cv.objs[1].ID != 2 || cv.objs[1].Name != "" || cv.objs[2].ID != 3 {
		t.Fatalf("back %+v", cv.objs)
	}
}
