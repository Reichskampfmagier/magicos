package main

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	tea "charm.land/bubbletea/v2"

	"magicos/internal/theme"
)

func press(m model, keys ...tea.KeyPressMsg) model {
	for _, k := range keys {
		mm, _ := m.Update(k)
		m = mm.(model)
	}
	return m
}

func keyPress(code rune) tea.KeyPressMsg { return tea.KeyPressMsg{Code: code} }

// fixture — папка с двумя файлами и одной подпапкой (пустой); outPath
// рядом. Модель стоит в fixture.
func fixture(t *testing.T) (model, string) {
	t.Helper()
	dir := t.TempDir()
	for _, name := range []string{"Zebra.txt", "apple.txt"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	sub := filepath.Join(dir, "sub")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "out")
	m := newModel(theme.New(true), dir, out)
	mm, _ := m.Update(tea.WindowSizeMsg{Height: 18}) // rows=15
	return mm.(model), out
}

// Число строк окна: min(15, высота−3), на низком терминале — сколько влезет.
func TestWindowSize(t *testing.T) {
	m, _ := fixture(t)
	for _, tc := range []struct{ h, rows int }{{20, 15}, {18, 15}, {8, 5}, {3, 1}, {1, 1}} {
		mm, _ := m.Update(tea.WindowSizeMsg{Height: tc.h})
		if got := mm.(model).rows; got != tc.rows {
			t.Fatalf("height %d: rows %d, want %d", tc.h, got, tc.rows)
		}
	}
}

// 100 файлов, окно 15 строк: список длиннее окна — под указатели
// «↑ N more» / «↓ N more» видно 13 строк (как в clock). Прокрутка
// минимальная: окно сдвигается только когда курсор уходит за край.
func TestScrollWindow(t *testing.T) {
	dir := t.TempDir()
	for i := range 100 {
		name := fmt.Sprintf("f%03d", i)
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	m := newModel(theme.New(true), dir, filepath.Join(t.TempDir(), "out"))
	mm, _ := m.Update(tea.WindowSizeMsg{Height: 18})
	m = mm.(model)

	for i := 0; i < 14; i++ { // до последнего видимого
		m = press(m, keyPress(tea.KeyDown))
	}
	if m.cursor != 14 {
		t.Fatalf("cursor %d, want 14", m.cursor)
	}
	lo, hi := m.window()
	if lo != 2 || hi != 15 {
		t.Fatalf("window [%d,%d), want [2,15)", lo, hi)
	}
	m = press(m, keyPress(tea.KeyDown)) // одна строка за край — окно сдвинулось
	if m.cursor != 15 {
		t.Fatalf("cursor %d, want 15", m.cursor)
	}
	lo, hi = m.window()
	if lo != 3 || hi != 16 {
		t.Fatalf("window [%d,%d), want [3,16)", lo, hi)
	}
	m = press(m, keyPress(tea.KeyUp)) // обратно: окно минимальной прокрутки не откатывается
	lo, hi = m.window()
	if lo != 3 || hi != 16 {
		t.Fatalf("window [%d,%d), want [3,16)", lo, hi)
	}
	for i := 0; i < 14; i++ { // до первой строки — окно откатилось
		m = press(m, keyPress(tea.KeyUp))
	}
	lo, hi = m.window()
	if lo != 0 || hi != 13 {
		t.Fatalf("window [%d,%d), want [0,13)", lo, hi)
	}
	m = press(m, keyPress(tea.KeyEnd)) // конец списка
	if m.cursor != 99 {
		t.Fatalf("cursor %d, want 99", m.cursor)
	}
	lo, hi = m.window()
	if lo != 87 || hi != 100 {
		t.Fatalf("window [%d,%d), want [87,100)", lo, hi)
	}
	m = press(m, keyPress(tea.KeyHome))
	if m.cursor != 0 {
		t.Fatalf("cursor %d, want 0", m.cursor)
	}
}

// Страницы: PgDn/PgUp двигают на размер окна, у краёв — не выходят.
func TestPageKeys(t *testing.T) {
	dir := t.TempDir()
	for i := range 100 {
		name := fmt.Sprintf("f%03d", i)
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	m := newModel(theme.New(true), dir, filepath.Join(t.TempDir(), "out"))
	mm, _ := m.Update(tea.WindowSizeMsg{Height: 18})
	m = mm.(model)
	m = press(m, keyPress(tea.KeyPgDown))
	if m.cursor != 15 {
		t.Fatalf("cursor %d, want 15", m.cursor)
	}
	m = press(m, keyPress(tea.KeyPgUp))
	if m.cursor != 0 {
		t.Fatalf("cursor %d, want 0", m.cursor)
	}
	m = press(m, keyPress(tea.KeyPgUp)) // за край — stays
	if m.cursor != 0 {
		t.Fatalf("cursor %d, want 0", m.cursor)
	}
}

// → входит в папку: курсор на первой строке; пустая папка — курсор −1.
// ← выходит на уровень вверх: курсор встаёт на папку, из которой вышли.
func TestUpDownNavigation(t *testing.T) {
	m, _ := fixture(t)
	// порядок: папки первыми — sub, Zebra.txt, apple.txt; курсор на sub (0)
	if len(m.entries) != 3 {
		t.Fatalf("entries %d", len(m.entries))
	}
	if m.entries[0].name != "sub" || !m.entries[0].dir {
		t.Fatalf("entries %+v", m.entries)
	}
	root := m.dir
	m = press(m, keyPress(tea.KeyRight)) // войти в sub
	if m.dir != filepath.Join(root, "sub") || len(m.entries) != 0 || m.cursor != -1 {
		t.Fatalf("dir %q entries %d cursor %d", m.dir, len(m.entries), m.cursor)
	}
	m = press(m, keyPress(tea.KeyLeft)) // выйти: курсор на «sub»
	if m.cursor != 0 || m.entries[0].name != "sub" {
		t.Fatalf("cursor %d entries %+v", m.cursor, m.entries)
	}
	// → на файле — ничего
	before := m.dir
	m = press(m, keyPress(tea.KeyDown), keyPress(tea.KeyRight))
	if m.dir != before {
		t.Fatalf("right on file changed dir to %q", m.dir)
	}
}

// Выход: Esc/Backspace/q/Ctrl+C — quit без файла; Enter — quit и
// абсолютный путь в файле.
func TestQuitKeys(t *testing.T) {
	for _, k := range []tea.KeyPressMsg{
		{Code: tea.KeyEscape},
		{Code: tea.KeyBackspace},
		{Code: 'q'},
		{Code: 'c', Mod: tea.ModCtrl},
	} {
		m, out := fixture(t)
		m = press(m, k)
		if !m.quit {
			t.Fatalf("key %+v: quit=false", k)
		}
		if _, err := os.Stat(out); err == nil {
			t.Fatalf("key %+v: result file written", k)
		}
	}
	m, out := fixture(t)
	m = press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if !m.quit {
		t.Fatal("enter: quit=false")
	}
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != m.dir+"\n" {
		t.Fatalf("file %q, want %q", data, m.dir+"\n")
	}
}

// Нечитаемая папка: ошибка видна, курсор −1, клавиши не паникуют.
func TestNoAccess(t *testing.T) {
	dir := t.TempDir()
	sub := filepath.Join(dir, "locked")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(sub, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(sub, 0o755) })
	m := newModel(theme.New(true), sub, filepath.Join(t.TempDir(), "out"))
	if m.err == "" || m.cursor != -1 || len(m.entries) != 0 {
		t.Fatalf("err %q cursor %d entries %d", m.err, m.cursor, len(m.entries))
	}
	// Клавиши списка ничего не меняют и не падают.
	m = press(m, keyPress(tea.KeyDown), keyPress(tea.KeyUp), keyPress(tea.KeyRight))
	if m.cursor != -1 || len(m.entries) != 0 {
		t.Fatalf("after keys: cursor %d entries %d", m.cursor, len(m.entries))
	}
	// ← выходит в читаемую родительскую папку: курсор на «locked».
	parent := filepath.Dir(m.dir)
	m = press(m, keyPress(tea.KeyLeft))
	if m.dir != parent || len(m.entries) != 1 || m.entries[0].name != "locked" || m.cursor != 0 {
		t.Fatalf("after left: dir %q entries %+v cursor %d", m.dir, m.entries, m.cursor)
	}
}

// h: без сообщений об отпускании — переключатель; с ними — пока зажата.
func TestHelp(t *testing.T) {
	m, _ := fixture(t)
	m = press(m, keyPress('h'))
	if !m.help {
		t.Fatal("help false after h")
	}
	m = press(m, keyPress('h'))
	if m.help {
		t.Fatal("help still true after second h (переключатель)")
	}
	m.releases = true // kitty сообщает об отпускании: h — пока зажата
	m = press(m, keyPress('h'))
	if !m.help {
		t.Fatal("help false after h")
	}
	mm, _ := m.Update(tea.KeyReleaseMsg{Code: 'h'})
	m = mm.(model)
	if m.help {
		t.Fatal("help still true after release")
	}
}
