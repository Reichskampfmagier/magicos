package main

import (
	"os"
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

// Модель с двумя связями (html, txt), тремя приложениями и таблицей
// типов, где есть только они.
func testModel(t *testing.T) model {
	t.Helper()
	dir := t.TempDir()
	g := filepath.Join(dir, "globs2")
	mt := filepath.Join(dir, "mime.types")
	writeTestFile(t, g, "80:text/html:*.html\n50:text/plain:*.txt\n")
	writeTestFile(t, mt, "")
	store, err := loadStore(filepath.Join(dir, "mimeapps.list"))
	if err != nil {
		t.Fatal(err)
	}
	store.set("text/plain", "nano.desktop")
	store.set("text/html", "firefox.desktop")
	m := newModel(store, loadMimeMapFrom(g, mt), appList{
		apps: []appInfo{
			{ID: "firefox.desktop", Name: "Firefox"},
			{ID: "imv.desktop", Name: "imv"},
			{ID: "nano.desktop", Name: "nano"},
		},
		names: map[string]string{
			"firefox.desktop": "Firefox",
			"nano.desktop":    "nano",
			"imv.desktop":     "imv",
		},
	})
	m.width, m.height = 80, 24
	return m
}

func fileOf(t *testing.T, m model) string {
	t.Helper()
	data, err := os.ReadFile(m.store.path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// Список отсортирован по типу; выбор — на первой строке.
func TestRowsSorted(t *testing.T) {
	m := testModel(t)
	if len(m.rows) != 2 || m.rows[0].typ != "html" || m.rows[1].typ != "txt" || m.cursor != 0 {
		t.Fatalf("rows: %+v cursor %d", m.rows, m.cursor)
	}
}

// Enter открывает список приложений для выбранного типа.
func TestEnterOpensPick(t *testing.T) {
	m := testModel(t)
	mm, _ := m.Update(enterMsg())
	m2 := mm.(model)
	if m2.view != viewPick || m2.pickKey != "text/html" {
		t.Fatalf("view %d pickKey %q", m2.view, m2.pickKey)
	}
}

// Буквы сужают список; Enter подвязывает приложение и пишет файл.
func TestPickFiltersAndBinds(t *testing.T) {
	m := testModel(t)
	m = press(m, enterMsg())
	m = press(m, text("imv")...)
	if len(m.found) != 1 || m.apps[m.found[0]].ID != "imv.desktop" {
		t.Fatalf("found: %v", m.found)
	}
	m = press(m, enterMsg())
	if m.view != viewList || len(m.store.entries) != 2 {
		t.Fatalf("view %d entries %v", m.view, m.store.entries)
	}
	if m.rows[0].key != "text/html" || m.rows[0].app != "imv.desktop" || m.cursor != 0 {
		t.Fatalf("rows: %+v cursor %d", m.rows, m.cursor)
	}
	if !strings.Contains(fileOf(t, m), "text/html=imv.desktop") {
		t.Fatalf("file:\n%s", fileOf(t, m))
	}
}

// Esc в выборе — назад, ничего не записано.
func TestPickEsc(t *testing.T) {
	m := testModel(t)
	m = press(m, enterMsg())
	m = press(m, text("fi")...)
	m = press(m, escMsg())
	if m.view != viewList || len(m.store.entries) != 2 {
		t.Fatalf("view %d entries %d", m.view, len(m.store.entries))
	}
}

// a — поле типа; введённое превращается в ключ связи (расширение → MIME).
func TestAddFlow(t *testing.T) {
	m := testModel(t)
	m = press(m, key('a', "a"))
	if m.view != viewAdd {
		t.Fatalf("view %d", m.view)
	}
	m = press(m, text("txt")...)
	if string(m.field) != "txt" {
		t.Fatalf("field %q", string(m.field))
	}
	m = press(m, enterMsg())
	if m.view != viewPick || m.pickKey != "text/plain" {
		t.Fatalf("view %d pickKey %q", m.view, m.pickKey)
	}
	if len(m.found) != 3 || m.sel != 0 {
		t.Fatalf("found %v sel %d", m.found, m.sel)
	}
	m = press(m, enterMsg()) // Firefox — первое в списке
	if m.view != viewList || len(m.rows) != 2 {
		t.Fatalf("view %d rows %+v", m.view, m.rows)
	}
	// выбор — на изменённой строке; существующая связь заменена
	if m.rows[m.cursor].key != "text/plain" || m.rows[m.cursor].app != "firefox.desktop" {
		t.Fatalf("rows: %+v cursor %d", m.rows, m.cursor)
	}
	if !strings.Contains(fileOf(t, m), "text/plain=firefox.desktop") {
		t.Fatalf("file:\n%s", fileOf(t, m))
	}
}

// Неизвестное расширение сохраняется как введено.
func TestAddUnknown(t *testing.T) {
	m := testModel(t)
	m = press(m, key('a', "a"))
	m = press(m, text("markdown")...)
	m = press(m, enterMsg())
	if m.view != viewPick || m.pickKey != "markdown" {
		t.Fatalf("view %d pickKey %q", m.view, m.pickKey)
	}
	m = press(m, enterMsg())
	if !strings.Contains(fileOf(t, m), "markdown=firefox.desktop") {
		t.Fatalf("file:\n%s", fileOf(t, m))
	}
}

// Пустое поле и Esc — отмена добавления.
func TestAddCancel(t *testing.T) {
	m := testModel(t)
	m = press(m, key('a', "a"), enterMsg())
	if m.view != viewList {
		t.Fatalf("enter on empty field: view %d", m.view)
	}
	m = press(m, key('a', "a"))
	m = press(m, text("md")...)
	m = press(m, escMsg())
	if m.view != viewList || len(m.store.entries) != 2 {
		t.Fatalf("esc: view %d entries %d", m.view, len(m.store.entries))
	}
}

// x — вопрос; Enter подтверждает; повторное нажатие не действует;
// Esc и любая другая клавиша — отмена.
func TestDeleteFlow(t *testing.T) {
	m := testModel(t)
	m = press(m, key('x', "x"))
	if !m.ask {
		t.Fatal("no question")
	}
	m = press(m, key('x', "x")) // двойное нажатие не выполняет действие
	if !m.ask || len(m.store.entries) != 2 {
		t.Fatalf("double x: ask %v entries %d", m.ask, len(m.store.entries))
	}
	m = press(m, escMsg())
	if m.ask || len(m.store.entries) != 2 {
		t.Fatal("esc must cancel the question")
	}
	m = press(m, key('x', "x"), key('a', "a")) // другая клавиша: снимает вопрос и делает своё
	if m.ask || m.view != viewAdd {
		t.Fatalf("key: ask %v view %d", m.ask, m.view)
	}
	m = press(m, escMsg()) // обратно к списку
	m = press(m, key('x', "x"), enterMsg())
	if len(m.store.entries) != 1 || m.store.entries[0].key != "text/plain" {
		t.Fatalf("entries: %v", m.store.entries)
	}
	if strings.Contains(fileOf(t, m), "text/html") {
		t.Fatalf("file:\n%s", fileOf(t, m))
	}
	if len(m.rows) != 1 || m.cursor != 0 {
		t.Fatalf("rows %d cursor %d", len(m.rows), m.cursor)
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
	if !strings.Contains(v, "html — Firefox") {
		t.Fatalf("view:\n%s", v)
	}
}

// Вид выбора: подпись типа, поле, список, подсказки.
func TestPickView(t *testing.T) {
	m := testModel(t)
	m = press(m, enterMsg())
	v := ansi.Strip(m.View().Content)
	for _, want := range []string{"html: ", "Firefox", "enter choose"} {
		if !strings.Contains(v, want) {
			t.Errorf("view lost %q:\n%s", want, v)
		}
	}
}

// Каретка — на месте следующего знака: после введённого текста; поле
// пусто — перед приглашением.
func TestFieldCaret(t *testing.T) {
	m := testModel(t)
	m = press(m, key('a', "a"))
	m = press(m, text("txt")...)
	v := ansi.Strip(m.View().Content)
	if !strings.Contains(v, "type: txt"+theme.GlyphCaret) {
		t.Fatalf("каретка должна идти после текста:\n%s", v)
	}
	m = press(m, backspaceMsg(), backspaceMsg(), backspaceMsg())
	v = ansi.Strip(m.View().Content)
	if !strings.Contains(v, "type: "+theme.GlyphCaret) {
		t.Fatalf("пустое поле — каретка после подписи:\n%s", v)
	}
	m = press(m, escMsg())
	m = press(m, enterMsg()) // выбор для html
	v = ansi.Strip(m.View().Content)
	if !strings.Contains(v, "html: "+theme.GlyphCaret+"filter") {
		t.Fatalf("каретка должна стоять перед приглашением:\n%s", v)
	}
}

// Фон выбранной строки — до конца содержимого, а не до края терминала.
func TestHighlightNotFullWidth(t *testing.T) {
	m := testModel(t)
	check := func(md model, where string) {
		t.Helper()
		for _, ln := range strings.Split(ansi.Strip(md.View().Content), "\n") {
			if strings.Contains(ln, theme.GlyphCursor) && strings.HasSuffix(ln, strings.Repeat(" ", 10)) {
				t.Errorf("%s: фон тянется до края терминала: %q", where, ln)
			}
		}
	}
	check(m, "list")
	check(press(m, enterMsg()), "pick")
}

// Приложения нет в списках — вместо имени показываем id.
func TestUnknownAppName(t *testing.T) {
	m := testModel(t)
	m.store.set("application/pdf", "unknown.desktop")
	m.rebuildRows("")
	if len(m.rows) != 3 || m.rows[0].key != "application/pdf" {
		t.Fatalf("rows: %+v", m.rows)
	}
	v := ansi.Strip(m.View().Content)
	if !strings.Contains(v, "application/pdf — unknown.desktop") {
		t.Fatalf("view:\n%s", v)
	}
}
