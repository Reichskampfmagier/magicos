package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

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

// typeKey — нажатие буквы так, как её шлёт терминал: с Text=rune (для
// полей ввода theme.EditText смотрит на Text, а не на Code).
func typeKey(r rune) tea.KeyPressMsg { return tea.KeyPressMsg{Code: r, Text: string(r)} }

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
	m := newModel(theme.New(), dir, out)
	mm, _ := m.Update(tea.WindowSizeMsg{Height: 18}) // rows=15
	return mm.(model), out
}

// visible — список, который сейчас видно (отфильтрован + отсортирован).
func visible(m model) []entry { return m.view }

// Число строк окна: min(maxRows, высота−3), на низком терминале — сколько влезет.
func TestWindowSize(t *testing.T) {
	m, _ := fixture(t)
	for _, tc := range []struct{ h, rows int }{{30, maxRows}, {20, 17}, {18, 15}, {8, 5}, {3, 1}, {1, 1}} {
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
	m := newModel(theme.New(), dir, filepath.Join(t.TempDir(), "out"))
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
	m := newModel(theme.New(), dir, filepath.Join(t.TempDir(), "out"))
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

// Выход: Esc/Backspace/q — quit без файла; Enter — quit и
// абсолютный путь в файле. Ctrl+C больше не выходит — он копирует (этап 3).
func TestQuitKeys(t *testing.T) {
	for _, k := range []tea.KeyPressMsg{
		{Code: tea.KeyEscape},
		{Code: tea.KeyBackspace},
		{Code: 'q'},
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
	m := newModel(theme.New(), sub, filepath.Join(t.TempDir(), "out"))
	if !m.noAccess || m.cursor != -1 || len(m.entries) != 0 {
		t.Fatalf("noAccess %v cursor %d entries %d", m.noAccess, m.cursor, len(m.entries))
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

// S: меню сортировки; буква срабатывает сразу и закрывает меню, Shift —
// убывание; Esc закрывает без выбора.
func TestSortMenu(t *testing.T) {
	m, _ := fixture(t)
	if m.menu != menuNone {
		t.Fatalf("menu %d at start", m.menu)
	}
	m = press(m, keyPress('s'))
	if m.menu != menuSort {
		t.Fatalf("menu %d after s", m.menu)
	}
	// буква name срабатывает сразу (возрастание), меню закрывается
	m = press(m, keyPress('n'))
	if m.sortKey != "name" || !m.sortAsc {
		t.Fatalf("sortKey %q asc %v", m.sortKey, m.sortAsc)
	}
	if m.menu != menuNone {
		t.Fatalf("menu open after letter: %d", m.menu)
	}
	// Shift+буква — убывание
	m = press(m, keyPress('s'), tea.KeyPressMsg{Code: 'n', Mod: tea.ModShift})
	if m.sortAsc || m.menu != menuNone {
		t.Fatalf("shift+n: asc %v menu %d", m.sortAsc, m.menu)
	}
	// size и дата — по умолчанию сначала больше и новее (убывание),
	// с Shift — наоборот
	m = press(m, keyPress('s'), keyPress('s')) // s в меню — вариант size (буква пункта)
	if m.sortKey != "size" || m.sortAsc {
		t.Fatalf("s: sortKey %q asc %v", m.sortKey, m.sortAsc)
	}
	m = press(m, keyPress('s'), tea.KeyPressMsg{Code: 'c', Mod: tea.ModShift})
	if m.sortKey != "btime" || !m.sortAsc {
		t.Fatalf("shift+c: sortKey %q asc %v", m.sortKey, m.sortAsc)
	}
	m = press(m, keyPress('s'), keyPress('m'))
	if m.sortKey != "mtime" || m.sortAsc {
		t.Fatalf("m: sortKey %q asc %v", m.sortKey, m.sortAsc)
	}
	// пробел выбирает подсвеченный вариант, как Enter
	m = press(m, keyPress('s'), keyPress(tea.KeyDown), keyPress(' '))
	if m.sortKey != "size" || m.menu != menuNone {
		t.Fatalf("space в S: sortKey %q menu %d", m.sortKey, m.menu)
	}
	// Shift+Enter и Shift+пробел — то же в обратную сторону
	m = press(m, keyPress('s'), keyPress(tea.KeyDown), tea.KeyPressMsg{Code: tea.KeyEnter, Mod: tea.ModShift})
	if m.sortKey != "size" || !m.sortAsc || m.menu != menuNone {
		t.Fatalf("shift+enter в S: sortKey %q asc %v menu %d", m.sortKey, m.sortAsc, m.menu)
	}
	m = press(m, keyPress('s'), tea.KeyPressMsg{Code: tea.KeySpace, Mod: tea.ModShift})
	if m.sortKey != "name" || m.sortAsc || m.menu != menuNone {
		t.Fatalf("shift+space в S: sortKey %q asc %v menu %d", m.sortKey, m.sortAsc, m.menu)
	}
	m = press(m, keyPress('v'), keyPress(tea.KeyDown), keyPress(' '))
	if !m.cols.created || m.menu != menuColumns {
		t.Fatalf("space в V: created %v menu %d", m.cols.created, m.menu)
	}
	m = press(m, keyPress(tea.KeyEsc), keyPress('s'), keyPress('s'))
	// Esc закрывает меню, сортировка сохраняется
	m = press(m, keyPress('s'), keyPress(tea.KeyEsc))
	if m.menu != menuNone {
		t.Fatalf("menu %d after esc", m.menu)
	}
	if m.sortKey != "size" {
		t.Fatalf("sortKey lost: %q", m.sortKey)
	}
}

// Стрелки в меню S/V двигают подсветку, Enter применяет подсвеченный
// вариант. Сортировка после Enter закрывается, колонки — нет (закрывает
// Esc).
func TestMenuArrowsEnter(t *testing.T) {
	m, _ := fixture(t)
	m = press(m, keyPress('s'))
	m = press(m, keyPress(tea.KeyDown)) // size
	m = press(m, keyPress(tea.KeyEnter))
	if m.sortKey != "size" {
		t.Fatalf("sortKey %q after down+enter", m.sortKey)
	}
	if m.menu != menuNone {
		t.Fatalf("sort menu open after enter: %d", m.menu)
	}
	// вернуть name: иначе колонка size видна принудительно
	m = press(m, keyPress('s'), keyPress('n'))
	if m.sortKey != "name" {
		t.Fatalf("sortKey %q", m.sortKey)
	}
	m = press(m, keyPress('v'))
	m = press(m, keyPress(tea.KeyEnter)) // подсвечен первый вариант — size
	if !m.cols.size {
		t.Fatal("size column off after enter in V menu")
	}
	m = press(m, keyPress(tea.KeyDown)) // второй вариант — created
	m = press(m, keyPress(tea.KeyEnter))
	if !m.cols.created {
		t.Fatal("created column off after down+enter in V menu")
	}
	m = press(m, keyPress(tea.KeyEsc))
	if m.menu != menuNone {
		t.Fatalf("menu %d after esc", m.menu)
	}
}

// V: меню колонок; s/c/m переключают колонки; Esc закрывает.
func TestColumnsMenu(t *testing.T) {
	m, _ := fixture(t)
	m = press(m, keyPress('v'))
	if m.menu != menuColumns {
		t.Fatalf("menu %d after v", m.menu)
	}
	// s — размер: вкл
	m = press(m, keyPress('s'))
	if !m.cols.size {
		t.Fatal("size column off after s")
	}
	if m.menu != menuColumns {
		t.Fatal("columns menu closed after letter")
	}
	// s повторно — выкл
	m = press(m, keyPress('s'))
	if m.cols.size {
		t.Fatal("size column still on after second s")
	}
	// c — создана, m — изменена
	m = press(m, keyPress('c'), keyPress('m'))
	if !m.cols.created || !m.cols.modified {
		t.Fatalf("cols %+v", m.cols)
	}
	m = press(m, keyPress(tea.KeyEsc))
	if m.menu != menuNone {
		t.Fatalf("menu %d after esc", m.menu)
	}
}

// Поиск: ctrl+f открывает поле; список фильтруется сразу по ходу ввода;
// буквы — просто буквы; ↓ уводит к файлам, текст остаётся; ↑ с верхней
// строки возвращает в поле; Esc снимает поиск.
func TestFilter(t *testing.T) {
	m, _ := fixture(t)
	if len(visible(m)) != 3 {
		t.Fatalf("entries %d", len(visible(m)))
	}
	m = press(m, tea.KeyPressMsg{Code: 'f', Mod: tea.ModCtrl})
	if !m.filterInput {
		t.Fatal("filter not open after ctrl+f")
	}
	// по ходу ввода: после «s» — sub (и только он: s есть лишь в sub)
	m = press(m, typeKey('s'))
	if len(visible(m)) != 1 || visible(m)[0].name != "sub" {
		t.Fatalf("после «s» не отфильтровано: %+v", visible(m))
	}
	// буквы в поле — просто буквы, не команды: s не открывает меню
	if m.menu != menuNone {
		t.Fatalf("s opened menu %d during filter input", m.menu)
	}
	// Backspace — список снова полный, сразу
	m = press(m, keyPress(tea.KeyBackspace))
	if len(visible(m)) != 3 {
		t.Fatalf("после backspace %d строк", len(visible(m)))
	}
	m = press(m, typeKey('t'), typeKey('x'), typeKey('t'))
	if len(visible(m)) != 2 {
		t.Fatalf("«txt»: %+v", visible(m))
	}
	// ↓ — к файлам: поле без фокуса, текст и фильтр остаются
	m = press(m, keyPress(tea.KeyDown))
	if m.filterInput || string(m.filterText) != "txt" || len(visible(m)) != 2 || m.cursor != 0 {
		t.Fatalf("после ↓: input=%v text=%q view=%d cursor=%d", m.filterInput, string(m.filterText), len(visible(m)), m.cursor)
	}
	m = press(m, keyPress(tea.KeyDown)) // вторая строка
	if m.cursor != 1 {
		t.Fatalf("курсор %d", m.cursor)
	}
	// ↑ со второй — на первую, ↑ с первой — в поле, каретка в конце
	m = press(m, keyPress(tea.KeyUp), keyPress(tea.KeyUp))
	if !m.filterInput || m.filterPos != 3 {
		t.Fatalf("↑ с верхней строки: input=%v pos=%d", m.filterInput, m.filterPos)
	}
	// Enter в поле — тоже к файлам
	m = press(m, keyPress(tea.KeyEnter))
	if m.filterInput || len(visible(m)) != 2 {
		t.Fatalf("enter в поле: input=%v view=%d", m.filterInput, len(visible(m)))
	}
	// Esc в списке сначала снимает поиск, а не закрывает
	m = press(m, keyPress(tea.KeyEsc))
	if m.quit || m.filter != "" || len(m.filterText) != 0 || len(visible(m)) != 3 {
		t.Fatalf("esc в списке: quit=%v filter=%q view=%d", m.quit, m.filter, len(visible(m)))
	}
}

// Esc в поле поиска снимает поиск: список полный, текста нет.
func TestFilterCancel(t *testing.T) {
	m, _ := fixture(t)
	m = press(m, tea.KeyPressMsg{Code: 'f', Mod: tea.ModCtrl})
	m = press(m, typeKey('z'), typeKey('e'), typeKey('b'), typeKey('r'), typeKey('a'))
	if string(m.filterText) != "zebra" || len(visible(m)) != 1 {
		t.Fatalf("filterText %q view %d", string(m.filterText), len(visible(m)))
	}
	m = press(m, keyPress(tea.KeyEsc))
	if m.filterInput || len(m.filterText) != 0 {
		t.Fatalf("filter not cancelled: input=%v text=%q", m.filterInput, string(m.filterText))
	}
	if len(visible(m)) != 3 {
		t.Fatalf("entries %d after cancel", len(visible(m)))
	}
}

// Переход в папку снимает поиск: в новой папке список полный.
func TestFilterClearedOnEnter(t *testing.T) {
	m, _ := fixture(t)
	m = press(m, tea.KeyPressMsg{Code: 'f', Mod: tea.ModCtrl})
	m = press(m, typeKey('s'), typeKey('u'), keyPress(tea.KeyDown), keyPress(tea.KeyRight))
	if m.filter != "" || len(m.filterText) != 0 {
		t.Fatalf("поиск остался в новой папке: %q", m.filter)
	}
}

// Каретка мигает как в остальных утилитах: открытие поля ставит picked
// (ритм от момента выбора) и назначает тик; тик двигает now, пока поле
// открыто; после закрытия поля тик останавливается.
func TestCaretPulse(t *testing.T) {
	m, _ := fixture(t)
	m = press(m, tea.KeyPressMsg{Code: 'f', Mod: tea.ModCtrl})
	if !m.filterInput || !m.ticking || m.picked.IsZero() {
		t.Fatalf("фильтр: поле не открылось с тиком каретки (ticking=%v picked=%v)", m.ticking, m.picked)
	}
	before := m.now
	mm, cmd := m.Update(pulseMsg(before.Add(time.Second)))
	m = mm.(model)
	if cmd == nil || !m.ticking || !m.now.After(before) {
		t.Fatal("тик при открытом поле должен продолжаться и двигать now")
	}
	m = press(m, keyPress(tea.KeyEsc)) // поле закрыто
	mm, cmd = m.Update(pulseMsg(m.now.Add(2 * time.Second)))
	m = mm.(model)
	if m.ticking || cmd != nil {
		t.Fatal("тик должен остановиться после закрытия поля")
	}
	m = press(m, keyPress('n')) // переименование: поле открывается с тиком
	if !m.renameInput || !m.ticking {
		t.Fatal("переименование: поле не открылось с тиком каретки")
	}
}

// Каретка ходит ←/→: знак вставляется на месте каретки, Backspace
// стирает знак перед кареткой. Так в переименовании и в фильтре.
func TestFieldCaretMove(t *testing.T) {
	m, _ := fixture(t)
	m = press(m, keyPress(tea.KeyDown)) // Zebra.txt
	m = press(m, keyPress('n'))
	if m.renamePos != len(m.renameText) {
		t.Fatalf("переименование: каретка %d, не в конце %d", m.renamePos, len(m.renameText))
	}
	m = press(m, keyPress(tea.KeyLeft), keyPress(tea.KeyLeft), keyPress(tea.KeyLeft), keyPress(tea.KeyLeft))
	m = press(m, typeKey('X'))
	if string(m.renameText) != "ZebraX.txt" || m.renamePos != 6 {
		t.Fatalf("переименование на месте каретки: %q pos %d", string(m.renameText), m.renamePos)
	}
	m = press(m, keyPress(tea.KeyBackspace))
	if string(m.renameText) != "Zebra.txt" || m.renamePos != 5 {
		t.Fatalf("backspace на месте каретки: %q pos %d", string(m.renameText), m.renamePos)
	}
	m = press(m, keyPress(tea.KeyRight), keyPress(tea.KeyRight))
	if m.renamePos != 7 {
		t.Fatalf("вправо: pos %d, want 7", m.renamePos)
	}
	// Фильтр: то же правило — знак на месте каретки
	m = press(m, keyPress(tea.KeyEsc))
	m = press(m, tea.KeyPressMsg{Code: 'f', Mod: tea.ModCtrl})
	m = press(m, typeKey('s'), typeKey('u'), typeKey('b'), keyPress(tea.KeyLeft), typeKey('X'))
	if string(m.filterText) != "suXb" || m.filterPos != 3 {
		t.Fatalf("фильтр на месте каретки: %q pos %d", string(m.filterText), m.filterPos)
	}
}

// fakeClip — подменяет швы буфера памятью: запись положить, чтение —
// вернуть то же (как в clipboard_test, но для тестов модели).
func fakeClip(t *testing.T) {
	t.Helper()
	origCopy, origPaste, origClear := wlCopyFn, wlPasteFn, wlClearFn
	t.Cleanup(func() { wlCopyFn, wlPasteFn, wlClearFn = origCopy, origPaste, origClear })
	var mime string
	var data []byte
	wlCopyFn = func(m string, d []byte) error { mime, data = m, d; return nil }
	wlClearFn = func() error { mime, data = "", nil; return nil }
	wlPasteFn = func(m string) ([]byte, error) {
		if m == mime {
			return data, nil
		}
		return nil, nil
	}
}

func ctrl(r rune) tea.KeyPressMsg { return tea.KeyPressMsg{Code: r, Mod: tea.ModCtrl} }

func alt(r rune) tea.KeyPressMsg { return tea.KeyPressMsg{Code: r, Mod: tea.ModAlt} }

// Ctrl+C копирует (не выходит!), Ctrl+V вставляет в другую папку;
// вырезание оригинал уносит.
func TestBufferCopyPaste(t *testing.T) {
	fakeClip(t)
	dir := t.TempDir()
	sub := filepath.Join(dir, "sub")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "x.txt"), []byte("data"), 0o644); err != nil {
		t.Fatal(err)
	}
	m := newModel(theme.New(), dir, filepath.Join(t.TempDir(), "out"))
	mm, _ := m.Update(tea.WindowSizeMsg{Height: 18})
	m = mm.(model)
	m = press(m, keyPress(tea.KeyDown), keyPress(' ')) // курсор на x.txt, выделить (sub — первая строка)
	m = press(m, ctrl('c'))
	if m.quit {
		t.Fatal("ctrl+c вышел — должен копировать")
	}
	if m.bufCount != 1 || m.bufCut {
		t.Fatalf("buf %d cut %v", m.bufCount, m.bufCut)
	}
	m = press(m, keyPress(tea.KeyUp), keyPress(tea.KeyRight)) // в sub
	if m.dir != sub {
		t.Fatalf("dir %q", m.dir)
	}
	m = press(m, ctrl('v'))
	data, err := os.ReadFile(filepath.Join(sub, "x.txt"))
	if err != nil || string(data) != "data" {
		t.Fatalf("paste: %q err %v", data, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "x.txt")); err != nil {
		t.Fatal("копия: оригинал пропал")
	}
}

// Ctrl+X: оригинал уезжает (перемещение), буфер пустеет.
func TestBufferCutPaste(t *testing.T) {
	fakeClip(t)
	dir := t.TempDir()
	sub := filepath.Join(dir, "sub")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "x.txt"), []byte("data"), 0o644); err != nil {
		t.Fatal(err)
	}
	m := newModel(theme.New(), dir, filepath.Join(t.TempDir(), "out"))
	mm, _ := m.Update(tea.WindowSizeMsg{Height: 18})
	m = mm.(model)
	m = press(m, keyPress(tea.KeyDown), keyPress(' ')) // курсор на x.txt, выделить
	m = press(m, ctrl('x'))
	if !m.bufCut || m.bufCount != 1 {
		t.Fatalf("buf %d cut %v", m.bufCount, m.bufCut)
	}
	m = press(m, keyPress(tea.KeyUp), keyPress(tea.KeyRight)) // в sub
	m = press(m, ctrl('v'))
	if _, err := os.Lstat(filepath.Join(dir, "x.txt")); err == nil {
		t.Fatal("оригинал всё ещё на месте — вырезание не сработало")
	}
	data, err := os.ReadFile(filepath.Join(sub, "x.txt"))
	if err != nil || string(data) != "data" {
		t.Fatalf("paste: %q err %v", data, err)
	}
	if m.bufCount != 0 {
		t.Fatalf("buf после вырезания %d", m.bufCount)
	}
}

// Копирование и вырезание без активного выделения не происходят: буфер
// остаётся пустым, ошибки нет.
func TestCopyWithoutSelectionNoop(t *testing.T) {
	fakeClip(t)
	m, _ := fixture(t)
	m = press(m, ctrl('c'))
	if m.bufCount != 0 || m.bufCut {
		t.Fatalf("buf %d cut %v — без выделения копирование не должно происходить", m.bufCount, m.bufCut)
	}
	if m.err != "" {
		t.Fatalf("ошибка без выделения: %s", m.err)
	}
	m = press(m, ctrl('x'))
	if m.bufCount != 0 || m.bufCut {
		t.Fatalf("buf %d cut %v — без выделения вырезание не должно происходить", m.bufCount, m.bufCut)
	}
	if m.err != "" {
		t.Fatalf("ошибка без выделения: %s", m.err)
	}
}

// Ctrl+Z после вырезанной вставки в другую папку: файл возвращается на
// своё место, журнал пуст.
func TestCutPasteUndo(t *testing.T) {
	fakeClip(t)
	dir := t.TempDir()
	sub := filepath.Join(dir, "sub")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "x.txt"), []byte("data"), 0o644); err != nil {
		t.Fatal(err)
	}
	m := newModel(theme.New(), dir, filepath.Join(t.TempDir(), "out"))
	mm, _ := m.Update(tea.WindowSizeMsg{Height: 18})
	m = mm.(model)
	m = press(m, keyPress(tea.KeyDown), keyPress(' ')) // x.txt, выделить
	m = press(m, ctrl('x'))
	if !m.bufCut || m.bufCount != 1 {
		t.Fatalf("buf %d cut %v", m.bufCount, m.bufCut)
	}
	m = press(m, keyPress(tea.KeyUp), keyPress(tea.KeyRight)) // в sub
	m = press(m, ctrl('v'))
	if _, err := os.Lstat(filepath.Join(dir, "x.txt")); err == nil {
		t.Fatal("оригинал всё ещё на месте — вырезание не сработало")
	}
	if _, err := os.Lstat(filepath.Join(sub, "x.txt")); err != nil {
		t.Fatalf("файл не переехал в sub: %v", err)
	}
	m = press(m, ctrl('z'))
	if m.err != "" {
		t.Fatalf("ctrl+z: %s", m.err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "x.txt"))
	if err != nil || string(data) != "data" {
		t.Fatalf("файл не вернулся: %q err %v", data, err)
	}
	if _, err := os.Lstat(filepath.Join(sub, "x.txt")); err == nil {
		t.Fatal("файл остался в sub после отмены")
	}
	if len(m.jr.entries) != 0 {
		t.Fatalf("журнал %d записей после отмены", len(m.jr.entries))
	}
}

// Копирование внутри той же папки — сразу keep both (нумерация), без меню.
func TestBufferSameDirCopy(t *testing.T) {
	fakeClip(t)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "x.txt"), []byte("data"), 0o644); err != nil {
		t.Fatal(err)
	}
	m := newModel(theme.New(), dir, filepath.Join(t.TempDir(), "out"))
	mm, _ := m.Update(tea.WindowSizeMsg{Height: 18})
	m = mm.(model)
	m = press(m, keyPress(' '), ctrl('c'), ctrl('v')) // выделить x.txt и скопировать
	if m.menu != menuNone {
		t.Fatalf("menu %d — в своей папке меню не должно быть", m.menu)
	}
	for _, name := range []string{"x.txt", "x 1.txt"} {
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil || string(data) != "data" {
			t.Fatalf("%s: %q err %v", name, data, err)
		}
	}
}

// collideSetup — dir/x.txt («from-a») и sub/x.txt («from-b»); модель в dir,
// курсор на x.txt, в буфере его путь (копия).
func collideSetup(t *testing.T) model {
	t.Helper()
	fakeClip(t)
	t.Setenv("HOME", t.TempDir())
	dir := t.TempDir()
	sub := filepath.Join(dir, "sub")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(p, s string) {
		if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(dir, "x.txt"), "from-a")
	write(filepath.Join(sub, "x.txt"), "from-b")
	m := newModel(theme.New(), dir, filepath.Join(t.TempDir(), "out"))
	mm, _ := m.Update(tea.WindowSizeMsg{Height: 18})
	m = mm.(model)
	m = press(m, keyPress(tea.KeyDown), keyPress(' ')) // x.txt (sub — первая строка), выделить
	m = press(m, ctrl('c'))
	if m.bufCount != 1 {
		t.Fatalf("buf %d", m.bufCount)
	}
	return m
}

// r/replace: вставляемое занимает место, оригинал — в корзину.
func TestCollideReplace(t *testing.T) {
	m := collideSetup(t)
	m = press(m, keyPress(tea.KeyUp), keyPress(tea.KeyRight)) // в sub
	m = press(m, ctrl('v'))
	if m.menu != menuCollide {
		t.Fatalf("menu %d после ctrl+v", m.menu)
	}
	m = press(m, keyPress('r'))
	if m.menu != menuNone {
		t.Fatalf("menu %d после r", m.menu)
	}
	if data, err := os.ReadFile(filepath.Join(m.dir, "x.txt")); err != nil || string(data) != "from-a" {
		t.Fatalf("заменённый файл %q err %v", data, err)
	}
	tdir, err := TrashDir(filepath.Join(m.dir, "x.txt"))
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(tdir, "files", "x.txt"))
	if err != nil || string(data) != "from-b" {
		t.Fatalf("корзина %q err %v", data, err)
	}
}

// s/skip: ничего не вставлено.
func TestCollideSkip(t *testing.T) {
	m := collideSetup(t)
	m = press(m, keyPress(tea.KeyUp), keyPress(tea.KeyRight))
	m = press(m, ctrl('v'))
	m = press(m, keyPress('s'))
	if data, err := os.ReadFile(filepath.Join(m.dir, "x.txt")); err != nil || string(data) != "from-b" {
		t.Fatalf("skip изменил файл: %q err %v", data, err)
	}
	if _, err := os.Lstat(filepath.Join(m.dir, "x 1.txt")); err == nil {
		t.Fatal("skip: лишний файл появился")
	}
}

// k/keep both: два файла — оригинал и вставка с номером.
func TestCollideKeep(t *testing.T) {
	m := collideSetup(t)
	m = press(m, keyPress(tea.KeyUp), keyPress(tea.KeyRight))
	m = press(m, ctrl('v'))
	m = press(m, keyPress('k'))
	if data, err := os.ReadFile(filepath.Join(m.dir, "x.txt")); err != nil || string(data) != "from-b" {
		t.Fatalf("оригинал %q err %v", data, err)
	}
	if data, err := os.ReadFile(filepath.Join(m.dir, "x 1.txt")); err != nil || string(data) != "from-a" {
		t.Fatalf("вставка %q err %v", data, err)
	}
}

// Esc снимает вопрос вставки: ничего не вставлено.
func TestCollideCancel(t *testing.T) {
	m := collideSetup(t)
	m = press(m, keyPress(tea.KeyUp), keyPress(tea.KeyRight))
	m = press(m, ctrl('v'))
	if m.menu != menuCollide {
		t.Fatalf("menu %d", m.menu)
	}
	m = press(m, keyPress(tea.KeyEsc))
	if m.menu != menuNone {
		t.Fatalf("menu %d после esc", m.menu)
	}
	if len(m.pendingCollide) != 0 {
		t.Fatalf("pending %v", m.pendingCollide)
	}
	if data, err := os.ReadFile(filepath.Join(m.dir, "x.txt")); err != nil || string(data) != "from-b" {
		t.Fatalf("отмена вставила: %q err %v", data, err)
	}
}

// Два диапазона накапливаются: shift+space берёт диапазон 4..8, ctrl+space
// добавляет 10, shift+space — диапазон 10..12; первый диапазон остаётся,
// строка 9 между ними не выделена.
func TestSelectionTwoRanges(t *testing.T) {
	dir := t.TempDir()
	for i := range 15 {
		name := fmt.Sprintf("f%02d", i)
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	m := newModel(theme.New(), dir, filepath.Join(t.TempDir(), "out"))
	down := func(n int) {
		for range n {
			m = press(m, keyPress(tea.KeyDown))
		}
	}
	up := func(n int) {
		for range n {
			m = press(m, keyPress(tea.KeyUp))
		}
	}
	down(7) // строка 8
	m = press(m, tea.KeyPressMsg{Code: ' ', Mod: tea.ModShift})
	up(4)                                                       // строка 4
	m = press(m, tea.KeyPressMsg{Code: ' ', Mod: tea.ModShift}) // диапазон 4..8
	if len(m.sel) != 5 {
		t.Fatalf("первый диапазон: %+v", m.sel)
	}
	down(6)                 // строка 10
	m = press(m, ctrl(' ')) // ctrl+space — добавить 10
	if len(m.sel) != 6 || !m.selected("f09") {
		t.Fatalf("ctrl+space не добавил 10: %+v", m.sel)
	}
	down(2)                                                     // строка 12
	m = press(m, tea.KeyPressMsg{Code: ' ', Mod: tea.ModShift}) // диапазон 10..12
	want := map[string]bool{"f03": true, "f04": true, "f05": true, "f06": true, "f07": true,
		"f09": true, "f10": true, "f11": true}
	if len(m.sel) != len(want) {
		t.Fatalf("два диапазона: %+v", m.sel)
	}
	for name := range want {
		if !m.selected(name) {
			t.Fatalf("нет в выделении %s: %+v", name, m.sel)
		}
	}
	if m.selected("f08") {
		t.Fatalf("строка 9 не должна быть выделена: %+v", m.sel)
	}
}

// Выделение: space выделяет только текущую строку и снимает предыдущие;
// ctrl+space добавляет или убирает текущую; shift+space — диапазон от
// последней выделенной; enter пишет путь папки (выделение на путь не влияет).
func TestSelection(t *testing.T) {
	m, _ := fixture(t)
	// порядок: sub (папка), Zebra.txt, apple.txt — курсор на sub
	if visible(m)[0].name != "sub" {
		t.Fatalf("entries %+v", visible(m))
	}
	m = press(m, keyPress(' ')) // space — только строка под курсором (sub)
	if len(m.sel) != 1 || !m.selected("sub") {
		t.Fatalf("after space sel %+v", m.sel)
	}
	m = press(m, keyPress(tea.KeyDown)) // Zebra.txt
	m = press(m, keyPress(' '))         // space — sub снят, выделена только Zebra
	if len(m.sel) != 1 || !m.selected("Zebra.txt") || m.selected("sub") {
		t.Fatalf("after second space sel %+v", m.sel)
	}
	m = press(m, ctrl(' ')) // ctrl+space — убрать текущую (Zebra)
	if len(m.sel) != 0 {
		t.Fatalf("ctrl+space не убрал: %+v", m.sel)
	}
	m = press(m, ctrl(' ')) // ctrl+space — вернуть
	if !m.selected("Zebra.txt") {
		t.Fatalf("ctrl+space не вернул: %+v", m.sel)
	}
	m = press(m, keyPress(tea.KeyDown))                         // apple.txt
	m = press(m, tea.KeyPressMsg{Code: ' ', Mod: tea.ModShift}) // shift+space — диапазон Zebra..apple
	if len(m.sel) != 2 || !m.selected("Zebra.txt") || !m.selected("apple.txt") || m.selected("sub") {
		t.Fatalf("after shift+space sel %+v", m.sel)
	}
	// enter пишет путь текущей папки, не падает
	out := filepath.Join(t.TempDir(), "out")
	m.outPath = out
	m = press(m, keyPress(tea.KeyEnter))
	if !m.quit {
		t.Fatal("enter did not quit")
	}
	data, err := os.ReadFile(out)
	if err != nil || string(data) != m.dir+"\n" {
		t.Fatalf("out file %q err %v", string(data), err)
	}
}

// X — вопрос «trash?», Enter — в корзину: файла нет в папке, есть в
// корзине (files/<имя>); запись «deleted» в журнал; Ctrl+Z возвращает
// файл на место.
func TestTrashKey(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "x.txt"), []byte("data"), 0o644); err != nil {
		t.Fatal(err)
	}
	m := newModel(theme.New(), dir, filepath.Join(t.TempDir(), "out"))
	mm, _ := m.Update(tea.WindowSizeMsg{Height: 18})
	m = mm.(model)
	m = press(m, keyPress(' '), keyPress('x')) // X — только выделенное
	if m.confirm != "trash?" {
		t.Fatalf("confirm %q, want «trash?»", m.confirm)
	}
	if _, err := os.Lstat(filepath.Join(dir, "x.txt")); err != nil {
		t.Fatal("файл ушёл до подтверждения")
	}
	m = press(m, keyPress(tea.KeyEnter))
	if _, err := os.Lstat(filepath.Join(dir, "x.txt")); err == nil {
		t.Fatal("файл всё ещё в папке — Enter не убрал в корзину")
	}
	if m.confirm != "" || len(m.sel) != 0 {
		t.Fatalf("после корзины: confirm %q sel %v", m.confirm, m.sel)
	}
	tdir, err := TrashDir(filepath.Join(dir, "x.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(filepath.Join(tdir, "files", "x.txt")); err != nil || string(data) != "data" {
		t.Fatalf("корзина: %q err %v", data, err)
	}
	if len(m.jr.entries) != 1 {
		t.Fatalf("журнал: %d записей, want 1", len(m.jr.entries))
	}
	// Ctrl+Z — файл на месте, запись из журнала снята.
	m = press(m, ctrl('z'))
	if data, err := os.ReadFile(filepath.Join(dir, "x.txt")); err != nil || string(data) != "data" {
		t.Fatalf("после ctrl+z: %q err %v", data, err)
	}
	if len(m.jr.entries) != 0 {
		t.Fatal("запись журнала не снята после отмены")
	}
}

// Корзина недоступна (HOME — никуда): X, Enter — причина видна и отдельный
// вопрос «delete forever?»; Enter сразу за ним не считается (защита от
// двойного Enter); Enter потом — RemoveAll насовсем, в журнал не попадает.
func TestTrashNoAccess(t *testing.T) {
	t.Setenv("HOME", "/nonexistent-home-for-ex-test")
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "x.txt"), []byte("data"), 0o644); err != nil {
		t.Fatal(err)
	}
	m := newModel(theme.New(), dir, filepath.Join(t.TempDir(), "out"))
	mm, _ := m.Update(tea.WindowSizeMsg{Height: 18})
	m = mm.(model)
	m = press(m, keyPress(' '), keyPress('x'), keyPress(tea.KeyEnter))
	if m.confirm != "delete forever?" {
		t.Fatalf("confirm %q, want «delete forever?»", m.confirm)
	}
	if !strings.Contains(m.err, "not trashed") {
		t.Fatalf("причина не видна: err %q", m.err)
	}
	m = press(m, keyPress(tea.KeyEnter)) // второй Enter той же серии — не ответ
	if _, err := os.Lstat(filepath.Join(dir, "x.txt")); err != nil {
		t.Fatalf("двойной Enter удалил насовсем: %v", err)
	}
	if m.confirm != "delete forever?" || !strings.Contains(m.err, "not trashed") {
		t.Fatalf("после раннего Enter: вопрос %q, причина %q", m.confirm, m.err)
	}
	m.askedAt = time.Now().Add(-time.Second) // прошло время — Enter осознанный
	m = press(m, keyPress(tea.KeyEnter))
	if _, err := os.Lstat(filepath.Join(dir, "x.txt")); err == nil {
		t.Fatal("файл не удалён насовсем после enter")
	}
	if m.confirm != "" {
		t.Fatal("вопрос не снят после подтверждения")
	}
	if len(m.jr.entries) != 0 {
		t.Fatal("удаление насовсем не должно быть в журнале")
	}
}

// Внешнее изменение после удаления (файл снова появился на том же месте) —
// Ctrl+Z отказывается словом с причиной; файл не тронут, запись осталась.
func TestUndoRefusal(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "x.txt"), []byte("data"), 0o644); err != nil {
		t.Fatal(err)
	}
	m := newModel(theme.New(), dir, filepath.Join(t.TempDir(), "out"))
	mm, _ := m.Update(tea.WindowSizeMsg{Height: 18})
	m = mm.(model)
	m = press(m, keyPress(' '), keyPress('x'), keyPress(tea.KeyEnter)) // выделить и в корзину, запись в журнале
	if err := os.WriteFile(filepath.Join(dir, "x.txt"), []byte("new"), 0o644); err != nil {
		t.Fatal(err)
	}
	m = press(m, ctrl('z')) // мир изменился — отказ
	if m.err == "" {
		t.Fatal("отмена должна отказаться словом")
	}
	if !strings.Contains(m.err, "cannot undo") {
		t.Fatalf("err %q", m.err)
	}
	if len(m.jr.entries) != 1 {
		t.Fatal("после отказа запись должна остаться в журнале")
	}
	// Файл не тронут: отказ не удалил и не вернул корзину.
	if data, err := os.ReadFile(filepath.Join(dir, "x.txt")); err != nil || string(data) != "new" {
		t.Fatalf("файл после отказа: %q err %v", data, err)
	}
}

// Вопрос «trash?»: повторный X — ничего; Esc снимает вопрос и больше
// ничего не делает; любая другая клавиша тоже снимает вопрос.
func TestConfirmEsc(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "x.txt"), []byte("data"), 0o644); err != nil {
		t.Fatal(err)
	}
	m := newModel(theme.New(), dir, filepath.Join(t.TempDir(), "out"))
	mm, _ := m.Update(tea.WindowSizeMsg{Height: 18})
	m = mm.(model)
	m = press(m, keyPress(' '), keyPress('x')) // X — только выделенное
	if m.confirm != "trash?" {
		t.Fatalf("confirm %q", m.confirm)
	}
	m = press(m, keyPress('x')) // повторное нажатие — ничего не меняется
	if m.confirm != "trash?" {
		t.Fatal("повторный X изменил вопрос")
	}
	if _, err := os.Lstat(filepath.Join(dir, "x.txt")); err != nil {
		t.Fatal("файл пропал при повторном X")
	}
	m = press(m, keyPress(tea.KeyEsc)) // Esc снимает вопрос, не выходит
	if m.confirm != "" {
		t.Fatal("esc не снял вопрос")
	}
	if m.quit {
		t.Fatal("esc не должен выходить, пока вопрос висит")
	}
	if _, err := os.Lstat(filepath.Join(dir, "x.txt")); err != nil {
		t.Fatal("файл пропал после esc")
	}
	// Любая другая клавиша тоже снимает вопрос.
	m = press(m, keyPress('x'))
	m = press(m, keyPress(tea.KeyDown))
	if m.confirm != "" {
		t.Fatal("вопрос должен сниматься любой клавишей")
	}
	if _, err := os.Lstat(filepath.Join(dir, "x.txt")); err != nil {
		t.Fatal("файл пропал после клавиши, снимавшей вопрос")
	}
}

// Замена при вставке (меню совпадения, r) попадает в журнал: Ctrl+Z
// возвращает старый файл на место (перекрывает вставленный).
func TestReplaceUndo(t *testing.T) {
	m := collideSetup(t)
	m = press(m, keyPress(tea.KeyUp), keyPress(tea.KeyRight)) // в sub
	m = press(m, ctrl('v'))
	if m.menu != menuCollide {
		t.Fatalf("menu %d после ctrl+v", m.menu)
	}
	m = press(m, keyPress('r')) // заменить: старый «from-b» — в корзину
	if m.menu != menuNone {
		t.Fatalf("menu %d после r", m.menu)
	}
	if data, err := os.ReadFile(filepath.Join(m.dir, "x.txt")); err != nil || string(data) != "from-a" {
		t.Fatalf("после замены: %q err %v", data, err)
	}
	m = press(m, ctrl('z'))
	if data, err := os.ReadFile(filepath.Join(m.dir, "x.txt")); err != nil || string(data) != "from-b" {
		t.Fatalf("после ctrl+z: %q err %v", data, err)
	}
	if len(m.jr.entries) != 0 {
		t.Fatal("запись журнала не снята после отмены")
	}
}

// R — переименование: поле предзаполнено старым именем, буквы — просто
// буквы, Enter применяет; запись «renamed» в журнале, Ctrl+Z возвращает
// имя.
func TestRename(t *testing.T) {
	m, _ := fixture(t)
	m = press(m, keyPress(tea.KeyDown)) // Zebra.txt (sub — первая строка)
	m = press(m, keyPress('n'))
	if !m.renameInput {
		t.Fatal("поле не открылось после r")
	}
	if string(m.renameText) != "Zebra.txt" {
		t.Fatalf("предзаполнение поля %q", string(m.renameText))
	}
	// Ctrl+Backspace стирает всё, буквы — просто буквы
	m = press(m, ctrl(tea.KeyBackspace))
	if len(m.renameText) != 0 {
		t.Fatalf("ctrl+backspace не стёр: %q", string(m.renameText))
	}
	m = press(m, typeKey('n'), typeKey('e'), typeKey('w'))
	if string(m.renameText) != "new" {
		t.Fatalf("renameText %q", string(m.renameText))
	}
	m = press(m, keyPress(tea.KeyEnter))
	if m.renameInput {
		t.Fatal("поле всё ещё открыто после enter")
	}
	if _, err := os.Lstat(filepath.Join(m.dir, "new")); err != nil {
		t.Fatalf("переименованного файла нет: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(m.dir, "Zebra.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("старое имя всё ещё на месте")
	}
	if len(m.jr.entries) != 1 {
		t.Fatalf("журнал: %d записей, want 1", len(m.jr.entries))
	}
	// Ctrl+Z — имя обратно, запись снята.
	m = press(m, ctrl('z'))
	if _, err := os.Lstat(filepath.Join(m.dir, "Zebra.txt")); err != nil {
		t.Fatalf("после ctrl+z: %v", err)
	}
	if len(m.jr.entries) != 0 {
		t.Fatal("запись журнала не снята после отмены")
	}
}

// Esc во время ввода нового имени отменяет: имя то же, журнала нет.
func TestRenameCancel(t *testing.T) {
	m, _ := fixture(t)
	m = press(m, keyPress(tea.KeyDown))
	m = press(m, keyPress('n'))
	m = press(m, typeKey('q')) // часть имени набрана
	m = press(m, keyPress(tea.KeyEsc))
	if m.renameInput || len(m.renameText) != 0 {
		t.Fatalf("ввод не отменён: input=%v text=%q", m.renameInput, string(m.renameText))
	}
	if _, err := os.Lstat(filepath.Join(m.dir, "Zebra.txt")); err != nil {
		t.Fatalf("имя изменилось после отмены: %v", err)
	}
	if len(m.jr.entries) != 0 {
		t.Fatal("журнал после отмены не пуст")
	}
	// пустое поле при Enter — тоже отмена (как Esc)
	m = press(m, keyPress('n'))
	m = press(m, ctrl(tea.KeyBackspace))
	m = press(m, keyPress(tea.KeyEnter))
	if _, err := os.Lstat(filepath.Join(m.dir, "Zebra.txt")); err != nil {
		t.Fatalf("пустое имя удалило файл: %v", err)
	}
	if len(m.jr.entries) != 0 {
		t.Fatal("пустое имя не должно быть в журнале")
	}
}

// Цель занята: переименование получает номер (UniqueName), оригинал цел.
func TestRenameCollision(t *testing.T) {
	m, _ := fixture(t)
	m = press(m, keyPress(tea.KeyDown), keyPress(tea.KeyDown)) // apple.txt
	m = press(m, keyPress('n'))
	m = press(m, ctrl(tea.KeyBackspace))
	for _, r := range "Zebra.txt" {
		m = press(m, typeKey(r))
	}
	m = press(m, keyPress(tea.KeyEnter))
	// Имя занято: отказ словами, поле открыто, ни один файл не тронут.
	if !m.renameInput || m.err != "Zebra.txt exists" {
		t.Fatalf("поле %v, err %q", m.renameInput, m.err)
	}
	if data, err := os.ReadFile(filepath.Join(m.dir, "Zebra.txt")); err != nil || string(data) != "x" {
		t.Fatalf("оригинал изменён: %q err %v", data, err)
	}
	if _, err := os.Lstat(filepath.Join(m.dir, "apple.txt")); err != nil {
		t.Fatal("apple.txt пропал")
	}
	// Поправили имя — переименовано, курсор на нём.
	m = press(m, keyPress(tea.KeyBackspace), keyPress(tea.KeyBackspace), keyPress(tea.KeyBackspace)) // «Zebra.»
	for _, r := range "md" {
		m = press(m, typeKey(r))
	}
	m = press(m, keyPress(tea.KeyEnter))
	if m.renameInput || m.err != "" {
		t.Fatalf("после правки: поле %v, err %q", m.renameInput, m.err)
	}
	if m.view[m.cursor].name != "Zebra.md" {
		t.Fatalf("курсор на %q", m.view[m.cursor].name)
	}
}

// Alt+C: меню n/p; n кладёт имена, p — пути (по одному на строку)
// в обычный текст (seam wlCopyFn через fakeClip).
func TestAltCMenu(t *testing.T) {
	fakeClip(t)
	m, _ := fixture(t)
	m = press(m, keyPress(tea.KeyDown)) // Zebra.txt
	m = press(m, alt('c'))
	if m.menu != menuCopyText {
		t.Fatalf("menu %d после alt+c", m.menu)
	}
	m = press(m, keyPress('n')) // имена
	if m.menu != menuNone {
		t.Fatalf("menu %d после n", m.menu)
	}
	data, _ := wlPasteFn(mimeText)
	if string(data) != "Zebra.txt" {
		t.Fatalf("имена: %q", data)
	}
	m = press(m, alt('c'))
	m = press(m, keyPress('p')) // пути
	if m.menu != menuNone {
		t.Fatalf("menu %d после p", m.menu)
	}
	data, _ = wlPasteFn(mimeText)
	if string(data) != filepath.Join(m.dir, "Zebra.txt") {
		t.Fatalf("пути: %q", data)
	}
	// несколько строк — по одному на строку (выделены Zebra.txt и apple.txt:
	// space берёт Zebra, ctrl+space добавляет apple)
	m = press(m, keyPress(' '), keyPress(tea.KeyDown), ctrl(' '))
	m = press(m, alt('c'), keyPress('n'))
	data, _ = wlPasteFn(mimeText)
	if got := strings.Split(string(data), "\n"); len(got) != 2 || got[0] != "Zebra.txt" || got[1] != "apple.txt" {
		t.Fatalf("несколько имён: %q", data)
	}
}

// F на текстовом файле: $EDITOR через editorFn (seam).
func TestFOpenText(t *testing.T) {
	orig := editorFn
	t.Cleanup(func() { editorFn = orig })
	var gotName string
	var gotArgs []string
	editorFn = func(name string, args ...string) error {
		gotName, gotArgs = name, args
		return nil
	}
	t.Setenv("EDITOR", "stub-editor")
	m, _ := fixture(t)
	m = press(m, keyPress(tea.KeyDown)) // Zebra.txt — текст
	m = press(m, keyPress('f'))
	if gotName != "stub-editor" || len(gotArgs) != 1 || gotArgs[0] != filepath.Join(m.dir, "Zebra.txt") {
		t.Fatalf("редактор %q args %v", gotName, gotArgs)
	}
}

// F на не-тексте и F на тексте с пустым $EDITOR — xdg-open (seam).
func TestFOpenOther(t *testing.T) {
	orig := xdgOpenFn
	t.Cleanup(func() { xdgOpenFn = orig })
	var got []string
	xdgOpenFn = func(path string) error { got = append(got, path); return nil }
	dir := t.TempDir()
	bin := filepath.Join(dir, "img.bin")
	if err := os.WriteFile(bin, []byte{0, 1, 2, 0}, 0o644); err != nil {
		t.Fatal(err)
	}
	txt := filepath.Join(dir, "note.txt")
	if err := os.WriteFile(txt, []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	m := newModel(theme.New(), dir, filepath.Join(t.TempDir(), "out"))
	mm, _ := m.Update(tea.WindowSizeMsg{Height: 18})
	m = mm.(model)
	// порядок: img.bin, note.txt (имена по возрастанию); курсор на 0
	if len(visible(m)) != 2 || visible(m)[0].name != "img.bin" {
		t.Fatalf("entries %+v", visible(m))
	}
	// img.bin — не текст: даже при заданном $EDITOR — xdg-open
	t.Setenv("EDITOR", "stub-editor")
	m = press(m, keyPress('f'))
	if len(got) != 1 || got[0] != bin {
		t.Fatalf("xdg-open для не-текста: %v", got)
	}
	// note.txt при пустом $EDITOR — xdg-open
	m = press(m, keyPress(tea.KeyDown))
	t.Setenv("EDITOR", "")
	m = press(m, keyPress('f'))
	if len(got) != 2 || got[1] != txt {
		t.Fatalf("xdg-open для текста без редактора: %v", got)
	}
}

// F на папке — войти в неё (как →).
func TestFOpenDir(t *testing.T) {
	m, _ := fixture(t)
	root := m.dir
	m = press(m, keyPress('f')) // курсор на sub
	if m.dir != filepath.Join(root, "sub") || len(m.entries) != 0 || m.cursor != -1 {
		t.Fatalf("dir %q entries %d cursor %d", m.dir, len(m.entries), m.cursor)
	}
}

// msgCollector — шов send: собирает сообщения фоновых операций.
type msgCollector struct {
	mu   sync.Mutex
	msgs []tea.Msg
}

func (c *msgCollector) send(msg tea.Msg) {
	c.mu.Lock()
	c.msgs = append(c.msgs, msg)
	c.mu.Unlock()
}

// wait ждёт, пока соберётся не меньше n сообщений (до 2 секунд).
func (c *msgCollector) wait(n int) []tea.Msg {
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		c.mu.Lock()
		have := len(c.msgs)
		c.mu.Unlock()
		if have >= n {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.msgs
}

// Фоновая операция: runOp считает операции, горутина шлёт итог; итог
// применяется в Update. Пока идёт — новые файловые действия «busy».
func TestBackgroundOp(t *testing.T) {
	c := &msgCollector{}
	m, _ := fixture(t)
	m.send = c.send
	release := make(chan struct{})
	m.runOp("copying", func(prog progFn) func(*model) {
		<-release
		return func(m *model) { m.err = "boom" }
	})
	if m.opsRunning != 1 {
		t.Fatalf("opsRunning %d", m.opsRunning)
	}
	m = press(m, keyPress(' '), keyPress('x'))
	if m.confirm != "" || m.err != "busy" {
		t.Fatalf("во время операции: confirm %q err %q", m.confirm, m.err)
	}
	close(release)
	var d opDoneMsg
	for _, msg := range c.wait(1) {
		if dm, ok := msg.(opDoneMsg); ok {
			d = dm
		}
	}
	if d.apply == nil || d.desc != "copying" {
		t.Fatalf("итог %+v", d)
	}
	mm, _ := m.Update(d)
	m = mm.(model)
	if m.opsRunning != 0 || m.err != "boom" || m.prog.active {
		t.Fatalf("после opDone: opsRunning %d err %q prog %v", m.opsRunning, m.err, m.prog.active)
	}
	// Опоздавший ход кончившейся операции строку не показывает.
	mm, _ = m.Update(opProgressMsg{desc: "copying", done: 1, total: 2})
	if mm.(model).prog.active {
		t.Fatal("строка прогресса после конца операции")
	}
}

// Ход операции: не раньше progDelay, потом — с процентами.
func TestOpProgressDelay(t *testing.T) {
	c := &msgCollector{}
	m, _ := fixture(t)
	m.send = c.send
	m.runOp("paste", func(prog progFn) func(*model) {
		prog(1, 4) // сразу — рано, не шлётся
		time.Sleep(progDelay + 50*time.Millisecond)
		prog(2, 4)
		return nil
	})
	var progs []opProgressMsg
	for _, msg := range c.wait(3) {
		if p, ok := msg.(opProgressMsg); ok {
			progs = append(progs, p)
		}
	}
	for _, p := range progs {
		if p.done == 1 {
			t.Fatalf("ранний ход отправлен: %+v", progs)
		}
	}
	if len(progs) == 0 || progs[len(progs)-1].done != 2 {
		t.Fatalf("ход %+v", progs)
	}
	if got := (opProg{desc: "paste", done: 2, total: 4}).text(); got != "paste 50%" {
		t.Fatalf("text %q", got)
	}
	if got := (opProg{desc: "delete"}).text(); got != "delete…" {
		t.Fatalf("text %q", got)
	}
}

// Esc во время операции — вопрос «wait?»; Enter — выход после последней.
func TestWaitOnQuit(t *testing.T) {
	c := &msgCollector{}
	m, _ := fixture(t)
	m.send = c.send
	release := make(chan struct{})
	m.runOp("copying", func(prog progFn) func(*model) {
		<-release
		return nil
	})
	m = press(m, keyPress(tea.KeyEsc))
	if m.confirm != "wait?" {
		t.Fatalf("confirm %q", m.confirm)
	}
	if m.quit {
		t.Fatal("выйден во время операции")
	}
	m = press(m, keyPress(tea.KeyEnter))
	if m.quit {
		t.Fatal("выйден до конца операции")
	}
	if !m.pendingQuit {
		t.Fatal("pendingQuit не поставлен")
	}
	close(release)
	var done tea.Msg
	for _, msg := range c.wait(1) {
		if _, ok := msg.(opDoneMsg); ok {
			done = msg
		}
	}
	mm, _ := m.Update(done)
	m = mm.(model)
	if !m.quit {
		t.Fatal("не вышел после последней операции")
	}
	if m.opsRunning != 0 {
		t.Fatalf("opsRunning %d", m.opsRunning)
	}
}

// inotify: курсор остаётся на своём имени после перечитывания.
func TestInotifyCursorStays(t *testing.T) {
	m, _ := fixture(t)
	m = press(m, keyPress(tea.KeyDown)) // Zebra.txt
	mm, _ := m.Update(dirChangedMsg{})
	m = mm.(model)
	if m.cursor < 0 || visible(m)[m.cursor].name != "Zebra.txt" {
		t.Fatalf("курсор после inotify: %+v", visible(m))
	}
}

// Меню совпадения: ↑↓ двигают подсветку, Enter и пробел выбирают
// подсвеченный вариант (а не отменяют вставку), Esc отменяет.
func TestCollideMenuKeys(t *testing.T) {
	open := func(t *testing.T) model {
		m := collideSetup(t)
		m = press(m, keyPress(tea.KeyUp), keyPress(tea.KeyRight), ctrl('v')) // в sub, вставить
		if m.menu != menuCollide {
			t.Fatalf("menu %d после ctrl+v", m.menu)
		}
		return m
	}
	read := func(m model) string {
		data, _ := os.ReadFile(filepath.Join(m.dir, "x.txt"))
		return string(data)
	}
	// ↓↓ — keep both, Enter: обе копии на месте
	m := open(t)
	m = press(m, keyPress(tea.KeyDown), keyPress(tea.KeyDown), keyPress(tea.KeyEnter))
	if m.menu != menuNone || read(m) != "from-b" {
		t.Fatalf("enter на keep both: menu %d x.txt %q", m.menu, read(m))
	}
	if es, _ := os.ReadDir(m.dir); len(es) != 2 {
		t.Fatalf("keep both: %d файлов", len(es))
	}
	// пробел на первом (replace) — заменяет
	m = open(t)
	m = press(m, keyPress(' '))
	if m.menu != menuNone || read(m) != "from-a" {
		t.Fatalf("пробел на replace: menu %d x.txt %q", m.menu, read(m))
	}
	// Esc — отмена: ничего не вставлено
	m = open(t)
	m = press(m, keyPress(tea.KeyEsc))
	if m.menu != menuNone || read(m) != "from-b" || len(m.pendingCollide) != 0 {
		t.Fatalf("esc: menu %d x.txt %q pending %v", m.menu, read(m), m.pendingCollide)
	}
}

// X, Ctrl+C, Ctrl+X без выделения ничего не делают: файл под курсором не
// удаляется и в буфер не попадает.
func TestActionsNeedSelection(t *testing.T) {
	fakeClip(t)
	m, _ := fixture(t)
	m = press(m, keyPress(tea.KeyDown)) // Zebra.txt, не выделен
	m = press(m, keyPress('x'), ctrl('c'), ctrl('x'))
	if _, err := os.Stat(filepath.Join(m.dir, "Zebra.txt")); err != nil {
		t.Fatalf("X без выделения удалил файл: %v", err)
	}
	if m.bufCount != 0 || m.confirm != "" {
		t.Fatalf("без выделения: buf %d confirm %q", m.bufCount, m.confirm)
	}
}

// Вырезанное вставляется один раз: после вставки буфер пуст, вторая
// вставка ничего не делает и не даёт ошибки.
func TestCutPasteOnce(t *testing.T) {
	fakeClip(t)
	dir := t.TempDir()
	for _, d := range []string{"a", "b"} {
		if err := os.Mkdir(filepath.Join(dir, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "a", "f.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	m := newModel(theme.New(), filepath.Join(dir, "a"), filepath.Join(t.TempDir(), "out"))
	mm, _ := m.Update(tea.WindowSizeMsg{Height: 18})
	m = mm.(model)
	m = press(m, keyPress(' '), ctrl('x'))                      // вырезать f.txt
	m = press(m, keyPress(tea.KeyLeft))                         // в dir
	m = press(m, keyPress(tea.KeyDown), keyPress(tea.KeyRight)) // в b
	if filepath.Base(m.dir) != "b" {
		t.Fatalf("не в b: %s", m.dir)
	}
	m = press(m, ctrl('v'))
	if _, err := os.Stat(filepath.Join(dir, "b", "f.txt")); err != nil || m.err != "" {
		t.Fatalf("первая вставка: %v err %q", err, m.err)
	}
	m = press(m, keyPress(tea.KeyLeft), keyPress(tea.KeyUp), keyPress(tea.KeyRight)) // в a
	m = press(m, ctrl('v'))
	if m.err != "" || len(m.view) != 0 {
		t.Fatalf("вторая вставка: err %q view %+v", m.err, m.view)
	}
}

// Ctrl+↑/↓ — сразу на пять строк, Shift+↑/↓ — в самый верх или низ; у
// краёв курсор не выходит.
func TestJumpKeys(t *testing.T) {
	dir := t.TempDir()
	for i := range 12 {
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("f%02d", i)), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	m := newModel(theme.New(), dir, filepath.Join(t.TempDir(), "out"))
	mm, _ := m.Update(tea.WindowSizeMsg{Height: 18})
	m = mm.(model)
	step := func(code rune, mod tea.KeyMod, want int) {
		t.Helper()
		m = press(m, tea.KeyPressMsg{Code: code, Mod: mod})
		if m.cursor != want {
			t.Fatalf("курсор %d, want %d", m.cursor, want)
		}
	}
	step(tea.KeyDown, tea.ModCtrl, 5)
	step(tea.KeyDown, tea.ModCtrl, 10)
	step(tea.KeyDown, tea.ModCtrl, 11) // у края — последняя
	step(tea.KeyUp, tea.ModCtrl, 6)
	step(tea.KeyUp, tea.ModShift, 0)
	step(tea.KeyDown, tea.ModShift, 11)
}

// Память курсора, как у yazi: вернувшись в папку, курсор встаёт на строку,
// с которой из неё ушли (вглубь — на папку, в которую вошли).
func TestCursorMemo(t *testing.T) {
	dir := t.TempDir()
	for _, d := range []string{"a", "b", "c", "b/x", "b/y", "b/z"} {
		if err := os.Mkdir(filepath.Join(dir, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	m := newModel(theme.New(), dir, filepath.Join(t.TempDir(), "out"))
	mm, _ := m.Update(tea.WindowSizeMsg{Height: 18})
	m = mm.(model)
	cur := func() string { return m.view[m.cursor].name }
	m = press(m, keyPress(tea.KeyDown), keyPress(tea.KeyRight)) // в b
	m = press(m, keyPress(tea.KeyDown), keyPress(tea.KeyDown))  // на z
	m = press(m, keyPress(tea.KeyLeft))                         // назад: курсор на b
	if cur() != "b" {
		t.Fatalf("после выхода: %q", cur())
	}
	m = press(m, keyPress(tea.KeyDown), keyPress(tea.KeyRight), keyPress(tea.KeyLeft)) // c и обратно
	m = press(m, keyPress(tea.KeyUp), keyPress(tea.KeyRight))                          // снова в b
	if cur() != "z" {
		t.Fatalf("в b курсор не на z, а на %q", cur())
	}
	m = press(m, keyPress(tea.KeyLeft), keyPress(tea.KeyDown), keyPress(tea.KeyRight)) // c: там не были глубже
	if len(m.view) != 0 && m.cursor != 0 {
		t.Fatalf("в c курсор %d", m.cursor)
	}
}
