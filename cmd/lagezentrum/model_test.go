package main

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"magicos/internal/theme"
)

// sized — модель окна w×h с настройками set.
func sized(set settings, w, h int) model {
	m := newModel(set, nil)
	m.open = true // база на месте; закрытый архив — base_test.go
	mm, _ := m.Update(tea.WindowSizeMsg{Width: w, Height: h})
	return mm.(model)
}

// press — модель после нажатия клавиши.
func press(t *testing.T, m model, k tea.KeyPressMsg) model {
	t.Helper()
	mm, _ := m.Update(k)
	return mm.(model)
}

var (
	altLeft  = tea.KeyPressMsg{Code: tea.KeyLeft, Mod: tea.ModAlt}
	altRight = tea.KeyPressMsg{Code: tea.KeyRight, Mod: tea.ModAlt}
	altV     = tea.KeyPressMsg{Code: 'v', Mod: tea.ModAlt}
	left     = tea.KeyPressMsg{Code: tea.KeyLeft}
	esc      = tea.KeyPressMsg{Code: tea.KeyEscape}
)

func TestLayoutTree(t *testing.T) {
	for _, c := range []struct {
		name         string
		w, h, treeW  int
		want         bool
		tree, editW  int
		small        bool
		wantTreeSeen bool
	}{
		{name: "по умолчанию", w: 120, h: 40, want: true, wantTreeSeen: true, tree: TreeWDef, editW: 120 - 2 - TreeWDef - 1},
		{name: "своя ширина", w: 120, h: 40, treeW: 50, want: true, wantTreeSeen: true, tree: 50, editW: 120 - 2 - 50 - 1},
		{name: "спрятано", w: 120, h: 40, want: false, editW: 118},
		// Ноутбук поуже: дерево сужается, редактору остаётся EditorWMin.
		{name: "сужается", w: 70, h: 30, treeW: 40, want: true, wantTreeSeen: true, tree: 70 - 3 - EditorWMin, editW: EditorWMin},
		// Совсем тесно: дерево прячется само.
		{name: "прячется", w: 50, h: 30, want: true, editW: 48},
		{name: "мало", w: MinW - 1, h: 30, want: true, small: true},
		{name: "низко", w: 120, h: MinH - 1, want: true, small: true},
	} {
		l := newLayout(c.w, c.h, c.want, c.treeW)
		if l.small != c.small {
			t.Errorf("%s: small = %v", c.name, l.small)
			continue
		}
		if c.small {
			continue
		}
		if l.tree != c.wantTreeSeen || l.treeW != c.tree || l.editW != c.editW {
			t.Errorf("%s: tree %v %d, editor %d; want %v %d, %d", c.name, l.tree, l.treeW, l.editW, c.wantTreeSeen, c.tree, c.editW)
		}
		if got := l.editX + l.editW + 1; got != c.w {
			t.Errorf("%s: редактор кончается в %d, окно %d", c.name, got, c.w)
		}
	}
}

func TestDragTreeW(t *testing.T) {
	for _, c := range []struct{ x, w, want int }{
		{x: 31, w: 120, want: 30},
		{x: 2, w: 120, want: TreeWMin},
		{x: 200, w: 120, want: maxTreeW(120)},
	} {
		if got := dragTreeW(c.x, c.w); got != c.want {
			t.Errorf("dragTreeW(%d, %d) = %d, want %d", c.x, c.w, got, c.want)
		}
	}
}

// Рамка ровно во всё окно: каждая строка шириной в окно, строк — в высоту.
func TestFrameFits(t *testing.T) {
	for _, set := range []settings{{}, {HideTree: true}, {TreeW: 70}} {
		for _, sz := range [][2]int{{120, 40}, {80, 24}, {50, 12}, {MinW, MinH}, {20, 5}} {
			m := sized(set, sz[0], sz[1])
			for _, mm := range []model{m, press(t, m, altV)} {
				lines := strings.Split(mm.render(), "\n")
				if len(lines) != sz[1] {
					t.Errorf("%v %v: %d строк", set, sz, len(lines))
				}
				for i, s := range lines {
					if w := lipgloss.Width(s); w > sz[0] || (i < len(lines)-1 && !mm.layout().small && w != sz[0]) {
						t.Errorf("%v %v: строка %d шириной %d: %q", set, sz, i, w, ansi.Strip(s))
					}
				}
			}
		}
	}
}

func TestSmallMessage(t *testing.T) {
	if s := ansi.Strip(sized(settings{}, 20, 5).render()); !strings.Contains(s, "window too small") {
		t.Errorf("нет сообщения о маленьком окне:\n%s", s)
	}
}

func TestFocus(t *testing.T) {
	m := sized(settings{}, 120, 40)
	if m.focus != focusEditor {
		t.Fatalf("при запуске фокус %v, want редактор", m.focus)
	}
	m = press(t, m, altLeft)
	if m.focus != focusTree {
		t.Errorf("alt+← — фокус %v, want дерево", m.focus)
	}
	m = press(t, m, altLeft) // левее нет
	if m.focus != focusTree {
		t.Errorf("alt+← у края — фокус %v", m.focus)
	}
	m = press(t, m, altRight)
	if m.focus != focusEditor {
		t.Errorf("alt+→ — фокус %v, want редактор", m.focus)
	}
	// Дерево спрятано — фокуса на нём не бывает.
	m = sized(settings{HideTree: true}, 120, 40)
	if m = press(t, m, altLeft); m.focus != focusEditor {
		t.Errorf("спрятанное дерево получило фокус")
	}
}

// Дерево с фокусом спряталось (окно сузили) — фокус на редакторе.
func TestFocusLeavesHiddenTree(t *testing.T) {
	m := press(t, sized(settings{}, 120, 40), altLeft)
	mm, _ := m.Update(tea.WindowSizeMsg{Width: 50, Height: 30})
	if mm.(model).focus != focusEditor {
		t.Errorf("фокус остался на спрятанном дереве")
	}
}

func TestPanelsMenu(t *testing.T) {
	m := press(t, sized(settings{}, 120, 40), altLeft)
	m = press(t, m, altV)
	if !m.menu {
		t.Fatal("alt+v не открыло меню")
	}
	mm, cmd := m.Update(left)
	m = mm.(model)
	if !m.set.HideTree || m.layout().tree {
		t.Error("← в меню не спрятало дерево")
	}
	if cmd == nil {
		t.Error("выбор не запоминается")
	}
	if m.focus != focusEditor {
		t.Error("фокус остался на спрятанном дереве")
	}
	if !m.menu {
		t.Error("меню закрылось после выбора")
	}
	m = press(t, m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.set.HideTree {
		t.Error("enter не вернул дерево")
	}
	if m = press(t, m, esc); m.menu {
		t.Error("esc не закрыл меню")
	}
}

// Русская раскладка: alt+м — та же клавиша, что alt+v.
func TestAltVRussian(t *testing.T) {
	m := press(t, sized(settings{}, 120, 40), tea.KeyPressMsg{Code: 'м', BaseCode: 'v', Mod: tea.ModAlt})
	if !m.menu {
		t.Error("alt+м не открыло меню")
	}
}

// Ctrl+H — помощь, пока зажата; Backspace — не помощь.
func TestHelpKey(t *testing.T) {
	ctrlH := tea.KeyPressMsg{Code: 'h', Mod: tea.ModCtrl}
	if k := theme.Key(ctrlH); k != "ctrl+h" {
		t.Fatalf("Ctrl+H = %q", k)
	}
	if k := theme.Key(tea.KeyPressMsg{Code: tea.KeyBackspace}); k == "ctrl+h" {
		t.Fatal("Backspace читается как Ctrl+H")
	}

	m := sized(settings{}, 120, 40)
	mm, _ := m.Update(tea.KeyboardEnhancementsMsg{Flags: 0b11111})
	m = mm.(model)
	if !m.releases {
		t.Fatal("терминал не сообщает об отпускании")
	}
	m = press(t, m, ctrlH)
	if !m.help {
		t.Fatal("Ctrl+H не показал подсказки")
	}
	if s := ansi.Strip(m.render()); !strings.Contains(s, "panels") {
		t.Errorf("в сетке нет подсказок:\n%s", s)
	}
	// Ctrl отпустили раньше H — отпускание приходит без Ctrl.
	mm, _ = m.Update(tea.KeyReleaseMsg{Code: 'h'})
	if mm.(model).help {
		t.Error("подсказки остались после отпускания H")
	}

	m = press(t, sized(settings{}, 120, 40), tea.KeyPressMsg{Code: tea.KeyBackspace})
	if m.help {
		t.Error("Backspace показал подсказки")
	}
}

func TestQuit(t *testing.T) {
	_, cmd := sized(settings{}, 120, 40).Update(tea.KeyPressMsg{Code: 'q', Mod: tea.ModCtrl})
	if cmd == nil {
		t.Fatal("Ctrl+Q ничего не сделал")
	}
	if _, ok := cmd().(tea.QuitMsg); !ok {
		t.Error("Ctrl+Q не выходит")
	}
	// Просто q — буква текста, не выход.
	if _, cmd := sized(settings{}, 120, 40).Update(tea.KeyPressMsg{Code: 'q', Text: "q"}); cmd != nil {
		t.Error("q без Ctrl что-то делает")
	}
}

// Фокус идёт за мышью из панели в панель, без клика.
func TestFocusFollowsMouse(t *testing.T) {
	m := sized(settings{}, 120, 40)
	b := m.layout().border()
	move := func(m model, x int, btn tea.MouseButton) model {
		mm, _ := m.Update(tea.MouseMotionMsg{X: x, Y: 5, Button: btn})
		return mm.(model)
	}
	if m = move(m, 3, tea.MouseNone); m.focus != focusTree {
		t.Fatal("мышь над деревом — фокус не там")
	}
	// Alt+→ увёл фокус, мышь шевельнулась внутри дерева — фокус остался.
	m = press(t, m, altRight)
	if m = move(m, 4, tea.MouseNone); m.focus != focusEditor {
		t.Error("движение внутри панели отняло фокус у клавиатуры")
	}
	// Над границей фокус не меняется.
	if m = move(m, b, tea.MouseNone); m.focus != focusEditor {
		t.Error("граница перевела фокус")
	}
	if m = move(m, b+5, tea.MouseNone); m.focus != focusEditor {
		t.Error("мышь над редактором — фокус не там")
	}
	if m = move(m, 3, tea.MouseNone); m.focus != focusTree {
		t.Error("мышь вернулась в дерево — фокус не там")
	}
	// С нажатой кнопкой (выделяют текст) фокус не прыгает.
	if m = move(m, b+5, tea.MouseLeft); m.focus != focusTree {
		t.Error("с нажатой кнопкой фокус перешёл")
	}
	// Строка подсказок — не панель.
	mm, _ := m.Update(tea.MouseMotionMsg{X: b + 5, Y: 39})
	if mm.(model).focus != focusTree {
		t.Error("строка подсказок перевела фокус")
	}
}

func TestMouse(t *testing.T) {
	m := sized(settings{}, 120, 40)
	b := m.layout().border()
	mm, _ := m.Update(tea.MouseClickMsg{X: 3, Y: 5, Button: tea.MouseLeft})
	if m = mm.(model); m.focus != focusTree {
		t.Error("клик по дереву не перевёл фокус")
	}
	mm, _ = m.Update(tea.MouseClickMsg{X: b + 5, Y: 5, Button: tea.MouseLeft})
	if m = mm.(model); m.focus != focusEditor {
		t.Error("клик по редактору не перевёл фокус")
	}
	// Тянем границу на 10 столбцов вправо.
	mm, _ = m.Update(tea.MouseClickMsg{X: b, Y: 5, Button: tea.MouseLeft})
	mm, _ = mm.Update(tea.MouseMotionMsg{X: b + 10, Y: 5, Button: tea.MouseLeft})
	mm, cmd := mm.Update(tea.MouseReleaseMsg{X: b + 10, Y: 5, Button: tea.MouseLeft})
	m = mm.(model)
	if got := m.layout().treeW; got != TreeWDef+10 {
		t.Errorf("ширина дерева %d, want %d", got, TreeWDef+10)
	}
	if m.drag || cmd == nil {
		t.Error("отпустили границу — ширина не запоминается")
	}
}

// Ctrl+I переключает read и write; выбор запоминается; Tab — не Ctrl+I.
func TestAppMode(t *testing.T) {
	m := sized(settings{}, 120, 40)
	if m.set.Write || m.modeLabel() != "read" {
		t.Fatal("при первом запуске не read")
	}
	if k := theme.Key(tea.KeyPressMsg{Code: tea.KeyTab}); k == "ctrl+i" {
		t.Fatal("Tab читается как Ctrl+I")
	}
	mm, cmd := m.Update(tea.KeyPressMsg{Code: 'i', Mod: tea.ModCtrl})
	m = mm.(model)
	if !m.set.Write || cmd == nil {
		t.Error("Ctrl+I не включил write или не запомнил")
	}
	if !strings.Contains(ansi.Strip(m.render()), "ctrl+i read") {
		t.Error("подсказка не зовёт обратно в read")
	}
	// Ничто, кроме Ctrl+I, режим не меняет.
	for _, k := range []tea.KeyPressMsg{esc, {Code: tea.KeyTab}, altV, esc, {Code: 'c', Mod: tea.ModCtrl}} {
		m = press(t, m, k)
	}
	if !m.set.Write {
		t.Error("режим сбился")
	}
	m = press(t, m, tea.KeyPressMsg{Code: 'ш', BaseCode: 'i', Mod: tea.ModCtrl}) // русская раскладка
	if m.set.Write {
		t.Error("Ctrl+ш не вернул read")
	}
}
