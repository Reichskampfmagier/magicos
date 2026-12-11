package main

import (
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"magicos/internal/theme"
)

func press(m model, keys ...tea.KeyPressMsg) model {
	for _, k := range keys {
		mm, _ := m.Update(k)
		m = mm.(model)
	}
	return m
}

func text(s string) []tea.KeyPressMsg {
	var out []tea.KeyPressMsg
	for _, r := range s {
		out = append(out, tea.KeyPressMsg{Code: r, Text: string(r)})
	}
	return out
}

func key(r rune, s string) tea.KeyPressMsg { return tea.KeyPressMsg{Code: r, Text: s} }
func enterMsg() tea.KeyPressMsg            { return tea.KeyPressMsg{Code: tea.KeyEnter} }
func escMsg() tea.KeyPressMsg              { return tea.KeyPressMsg{Code: tea.KeyEscape} }
func backspaceMsg() tea.KeyPressMsg        { return tea.KeyPressMsg{Code: tea.KeyBackspace} }

// Модель с тремя алиасами в файле.
func testModel(t *testing.T) model {
	t.Helper()
	path := filepath.Join(t.TempDir(), ".bashrc")
	writeTestFile(t, path, "alias Zebra='z'\nalias apple='a'\nalias mango='m'\n")
	s, err := loadStore(path)
	if err != nil {
		t.Fatal(err)
	}
	m := newModel(s)
	m.width, m.height = 80, 24
	return m
}

// Список отсортирован по имени без учёта регистра; выбор — на первой строке.
func TestRowsSorted(t *testing.T) {
	m := testModel(t)
	if len(m.rows) != 3 || m.rows[0].name != "apple" || m.rows[1].name != "mango" || m.rows[2].name != "Zebra" || m.cursor != 0 {
		t.Fatalf("rows: %+v cursor %d", m.rows, m.cursor)
	}
}

// a → поле имени → Enter → поле команды → Enter: файл записан,
// выбор — на новой строке, статус «saved · restart shell».
func TestAddFlow(t *testing.T) {
	m := testModel(t)
	m = press(m, key('a', "a"))
	if m.view != viewAddName {
		t.Fatalf("view %d", m.view)
	}
	m = press(m, text("qwen4")...)
	if string(m.field) != "qwen4" {
		t.Fatalf("field %q", string(m.field))
	}
	m = press(m, enterMsg())
	if m.view != viewAddCmd {
		t.Fatalf("view %d", m.view)
	}
	if len(m.field) != 0 {
		t.Fatalf("поле команды должно быть пустым: %q", string(m.field))
	}
	m = press(m, text("echo hi")...)
	m = press(m, enterMsg())
	if m.view != viewList || len(m.rows) != 4 {
		t.Fatalf("view %d rows %+v", m.view, m.rows)
	}
	if m.rows[m.cursor].name != "qwen4" {
		t.Fatalf("выбор не на новой строке: %+v cursor %d", m.rows, m.cursor)
	}
	if !strings.Contains(fileOf(t, m.store.path), "alias qwen4='echo hi'") {
		t.Fatalf("file:\n%s", fileOf(t, m.store.path))
	}
	if m.status != "saved · restart shell" {
		t.Fatalf("status %q", m.status)
	}
}

// Пустое или неверное имя: статус «bad name», из поля не выходим.
func TestAddBadName(t *testing.T) {
	m := testModel(t)
	m = press(m, key('a', "a"))
	m = press(m, text("foo-bar")...)
	m = press(m, enterMsg())
	if m.view != viewAddName || m.status != "bad name" {
		t.Fatalf("view %d status %q", m.view, m.status)
	}
	m = press(m, enterMsg()) // пустое поле — тоже «bad name»
	if m.view != viewAddName || m.status != "bad name" {
		t.Fatalf("view %d status %q", m.view, m.status)
	}
}

// Существующее имя: статус «exists», из поля не выходим.
func TestAddDuplicateName(t *testing.T) {
	m := testModel(t)
	m = press(m, key('a', "a"))
	m = press(m, text("apple")...)
	m = press(m, enterMsg())
	if m.view != viewAddName || m.status != "exists" {
		t.Fatalf("view %d status %q", m.view, m.status)
	}
}

// Пустая команда: статус «empty command», из поля не выходим.
func TestAddEmptyCommand(t *testing.T) {
	m := testModel(t)
	m = press(m, key('a', "a"))
	m = press(m, text("newalias")...)
	m = press(m, enterMsg())
	if m.view != viewAddCmd {
		t.Fatalf("view %d", m.view)
	}
	m = press(m, enterMsg())
	if m.view != viewAddCmd || m.status != "empty command" {
		t.Fatalf("view %d status %q", m.view, m.status)
	}
}

// f на строке: поле предзаполнено текущим значением; Enter пишет файл.
// Enter в списке — то же действие.
func TestEditFlow(t *testing.T) {
	m := testModel(t)
	m = press(m, key('f', "f"))
	if m.view != viewEditCmd {
		t.Fatalf("view %d", m.view)
	}
	if string(m.field) != "a" {
		t.Fatalf("поле должно быть предзаполнено: %q", string(m.field))
	}
	m = press(m, text("2")...)
	m = press(m, enterMsg())
	if m.view != viewList {
		t.Fatalf("view %d", m.view)
	}
	if !strings.Contains(fileOf(t, m.store.path), "alias apple='a2'") {
		t.Fatalf("file:\n%s", fileOf(t, m.store.path))
	}
	m = press(m, enterMsg()) // Enter в списке — правка той же строки
	if m.view != viewEditCmd || string(m.field) != "a2" {
		t.Fatalf("view %d field %q", m.view, string(m.field))
	}
	m = press(m, escMsg())
	if m.view != viewList {
		t.Fatalf("view %d", m.view)
	}
}

// x — вопрос; Enter подтверждает; двойное нажатие не действует;
// Esc и любая другая клавиша — отмена.
func TestDeleteFlow(t *testing.T) {
	m := testModel(t)
	m = press(m, key('x', "x"))
	if !m.ask {
		t.Fatal("no question")
	}
	m = press(m, key('x', "x")) // двойное нажатие не выполняет действие
	if !m.ask || len(m.rows) != 3 {
		t.Fatalf("double x: ask %v rows %d", m.ask, len(m.rows))
	}
	m = press(m, escMsg())
	if m.ask || len(m.rows) != 3 {
		t.Fatal("esc must cancel the question")
	}
	m = press(m, key('x', "x"), key('a', "a")) // другая клавиша: снимает вопрос и делает своё
	if m.ask || m.view != viewAddName {
		t.Fatalf("key: ask %v view %d", m.ask, m.view)
	}
	m = press(m, escMsg()) // обратно к списку
	m = press(m, key('x', "x"), enterMsg())
	if len(m.rows) != 2 || m.rows[0].name != "mango" {
		t.Fatalf("rows: %+v", m.rows)
	}
	if strings.Contains(fileOf(t, m.store.path), "apple") {
		t.Fatalf("file:\n%s", fileOf(t, m.store.path))
	}
}

// q, Esc и Backspace вне поля выходят.
func TestQuit(t *testing.T) {
	m := testModel(t)
	mm, cmd := m.Update(key('q', "q"))
	if !mm.(model).quit || cmd == nil {
		t.Fatal("q must quit")
	}
	m = testModel(t)
	mm, _ = m.Update(escMsg())
	if !mm.(model).quit {
		t.Fatal("esc must quit")
	}
	m = testModel(t)
	mm, _ = m.Update(backspaceMsg())
	if !mm.(model).quit {
		t.Fatal("backspace outside a field — same as esc")
	}
}

// Чип вопроса виден у выбранной строки.
func TestDeleteChip(t *testing.T) {
	m := testModel(t)
	m = press(m, key('x', "x"))
	v := ansi.Strip(m.View().Content)
	if !strings.Contains(v, "delete?") {
		t.Fatalf("view:\n%s", v)
	}
	if !strings.Contains(v, "apple — a") {
		t.Fatalf("view:\n%s", v)
	}
}

// Каретка — на месте следующего знака: после введённого текста; поле
// пусто — после подписи.
func TestFieldCaret(t *testing.T) {
	m := testModel(t)
	m = press(m, key('a', "a"))
	m = press(m, text("qwen4")...)
	v := ansi.Strip(m.View().Content)
	if !strings.Contains(v, "name: qwen4"+theme.GlyphCaret) {
		t.Fatalf("каретка должна идти после текста:\n%s", v)
	}
	m = press(m, backspaceMsg(), backspaceMsg(), backspaceMsg(), backspaceMsg(), backspaceMsg())
	v = ansi.Strip(m.View().Content)
	if !strings.Contains(v, "name: "+theme.GlyphCaret) {
		t.Fatalf("пустое поле — каретка после подписи:\n%s", v)
	}
}

// Фон выбранной строки — до конца содержимого, а не до края терминала.
func TestHighlightNotFullWidth(t *testing.T) {
	m := testModel(t)
	for _, ln := range strings.Split(ansi.Strip(m.View().Content), "\n") {
		if strings.Contains(ln, theme.GlyphCursor) && strings.HasSuffix(ln, strings.Repeat(" ", 10)) {
			t.Errorf("фон тянется до края терминала: %q", ln)
		}
	}
}
