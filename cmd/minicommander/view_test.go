package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"magicos/internal/theme"
)

func viewAt(t *testing.T, m model, w, h int) string {
	t.Helper()
	mm, _ := m.Update(tea.WindowSizeMsg{Width: w, Height: h})
	return mm.(model).View().Content
}

// Выход — пустой кадр: меню стирается.
func TestViewQuit(t *testing.T) {
	m, _ := fixture(t)
	m = press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if got := m.View().Content; got != "" {
		t.Fatalf("quit view: %q", got)
	}
}

// Список виден: имена, позиция 1/3, путь.
func TestViewShowsRows(t *testing.T) {
	m, _ := fixture(t)
	content := viewAt(t, m, 80, 18)
	for _, want := range []string{"Zebra.txt", "apple.txt", "sub", "1/3"} {
		if !strings.Contains(content, want) {
			t.Fatalf("view without %q:\n%s", want, content)
		}
	}
}

// Верхняя и нижняя линии замыкают строку чертами у обоих краёв: «─ … ─»,
// вокруг текста — по одному пробелу с каждой стороны.
func TestViewEdgeMargins(t *testing.T) {
	m, _ := fixture(t)
	content := viewAt(t, m, 80, 18)
	lines := strings.Split(content, "\n")
	starts := func(name, raw string) {
		t.Helper()
		plain := ansi.Strip(raw)
		// Слева: черта и один пробел.
		if !strings.HasPrefix(plain, "─ ") || strings.HasPrefix(plain, "─  ") {
			t.Fatalf("%s: черта и отступ не симметричны: %q", name, raw)
		}
	}
	starts("верхняя линия", lines[0])
	var hints string
	for _, l := range lines {
		if strings.Contains(l, "move") || strings.Contains(l, "h help") {
			hints = l
			break
		}
	}
	if hints == "" {
		t.Fatalf("строки подсказок нет:\n%s", content)
	}
	starts("строка подсказок", hints)
	// Справа: верхняя линия кончается позицией, пробелом и чертой; строка
	// подсказок без хвоста замыкается самой линией.
	top := ansi.Strip(lines[0])
	if !strings.HasSuffix(top, " ─") || strings.HasSuffix(top, "  ─") {
		t.Fatalf("верхняя линия не замыкается чертой: %q", lines[0])
	}
	if !strings.HasSuffix(ansi.Strip(hints), "─") {
		t.Fatalf("строка подсказок не замыкается чертой: %q", hints)
	}
}

// Дом показывается как ~/ (сам дом — «~/», вложенная папка — «~/work»).
func TestViewTilde(t *testing.T) {
	home := t.TempDir()
	work := filepath.Join(home, "work")
	if err := os.Mkdir(work, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	m := newModel(theme.New(), work, filepath.Join(t.TempDir(), "out"))
	if !strings.Contains(viewAt(t, m, 80, 18), "~/work") {
		t.Fatalf("view without ~/work:\n%s", viewAt(t, m, 80, 18))
	}
	m = newModel(theme.New(), home, filepath.Join(t.TempDir(), "out"))
	top := strings.Split(viewAt(t, m, 80, 18), "\n")[0]
	if !strings.Contains(top, "~/") {
		t.Fatalf("home view top line without ~/:\n%s", top)
	}
}

// Боковых линий нет: ни │, ни углов рамки — только верхняя и нижняя
// линии с содержимым (как у superfetch в строчной форме).
func TestViewNoFrameSides(t *testing.T) {
	m, _ := fixture(t)
	content := viewAt(t, m, 80, 18)
	for _, ch := range []string{"│", "┌", "┐", "└", "┘"} {
		if strings.Contains(content, ch) {
			t.Fatalf("view contains %q:\n%s", ch, content)
		}
	}
}

// Список длиннее окна: указатели «↑ N more» / «↓ N more» сверху и снизу,
// видно rows−2 строк (как в clock).
func TestViewTruncIndicators(t *testing.T) {
	dir := t.TempDir()
	for i := range 100 {
		name := fmt.Sprintf("f%03d", i)
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	m := newModel(theme.New(), dir, filepath.Join(t.TempDir(), "out"))

	content := viewAt(t, m, 80, 18) // курсор в начале: сверху ничего, снизу 87
	if !strings.Contains(content, "↓ 87 more") {
		t.Fatalf("view without «↓ 87 more»:\n%s", content)
	}
	if strings.Contains(content, "↑ 87 more") {
		t.Fatalf("view with «↑ 87 more» at top:\n%s", content)
	}

	m = press(m, keyPress(tea.KeyEnd)) // курсор в конце: сверху 87, снизу ничего
	content = viewAt(t, m, 80, 18)
	if !strings.Contains(content, "↑ 87 more") {
		t.Fatalf("view without «↑ 87 more»:\n%s", content)
	}
	if strings.Contains(content, "↓ 87 more") {
		t.Fatalf("view with «↓ 87 more» at bottom:\n%s", content)
	}
}

// Пустая папка — «empty» и позиция 0/0.
func TestViewEmpty(t *testing.T) {
	m := newModel(theme.New(), t.TempDir(), filepath.Join(t.TempDir(), "out"))
	content := viewAt(t, m, 80, 18)
	if !strings.Contains(content, "empty") || !strings.Contains(content, "0/0") {
		t.Fatalf("view:\n%s", content)
	}
}

// Нечитаемая папка — «no access».
func TestViewNoAccess(t *testing.T) {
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
	if !strings.Contains(viewAt(t, m, 80, 18), "no access") {
		t.Fatal("view without no access")
	}
}

// Узкий терминал: ни одна строка не шире окна.
func TestViewFitsWidth(t *testing.T) {
	m, _ := fixture(t)
	content := viewAt(t, m, 20, 6)
	for _, l := range strings.Split(content, "\n") {
		if w := ansi.StringWidth(ansi.Strip(l)); w > 20 {
			t.Fatalf("line width %d > 20: %q", w, l)
		}
	}
}

// Сетка подсказок вместо содержимого, когда строка не влезает и h зажата.
func TestViewHelpGrid(t *testing.T) {
	m, _ := fixture(t)
	m.releases = true
	m = press(m, keyPress('h'))
	plain := viewAt(t, m, 120, 18)
	grid := viewAt(t, m, 20, 18)
	if plain == grid {
		t.Fatal("help grid не отличается от обычного вида")
	}
	if !strings.Contains(grid, "move") {
		t.Fatalf("grid without hints:\n%s", grid)
	}
}

// Меню S/V заменяет область списка: видны варианты, файлов нет.
func TestViewMenuReplacesList(t *testing.T) {
	m, _ := fixture(t)
	m = press(m, keyPress('s'))
	content := viewAt(t, m, 80, 18)
	if !strings.Contains(content, "name") || !strings.Contains(content, "size") {
		t.Fatalf("sort menu options not shown:\n%s", content)
	}
	if strings.Contains(content, "Zebra.txt") {
		t.Fatalf("file list still shown in sort menu:\n%s", content)
	}
	m = press(m, keyPress(tea.KeyEsc))
	content = viewAt(t, m, 80, 18)
	if !strings.Contains(content, "Zebra.txt") {
		t.Fatalf("file list not back after esc:\n%s", content)
	}
}

// Поиск виден в верхней линии вместо пути: с кареткой, пока фокус в
// поле, и без неё, когда фокус ушёл к файлам; снят — снова путь.
func TestViewFilterInput(t *testing.T) {
	m, _ := fixture(t)
	m = press(m, tea.KeyPressMsg{Code: 'f', Mod: tea.ModCtrl})
	m = press(m, typeKey('z'))
	top := func() string { return ansi.Strip(strings.Split(viewAt(t, m, 80, 18), "\n")[0]) }
	if l := top(); !strings.Contains(l, "find z"+theme.GlyphCaret) {
		t.Fatalf("поле поиска не в верхней линии: %q", l)
	}
	m = press(m, keyPress(tea.KeyDown))
	if l := top(); !strings.Contains(l, "find z") || strings.Contains(l, theme.GlyphCaret) {
		t.Fatalf("после ↓ текст поиска должен остаться без каретки: %q", l)
	}
	m = press(m, keyPress(tea.KeyEsc))
	if l := top(); strings.Contains(l, "find") {
		t.Fatalf("поиск снят, а в верхней линии он: %q", l)
	}
}

// Поле переименования — в строке файла: во время редактирования в строке
// только имя; верхняя линия показывает путь, а не поле.
func TestViewRenameInput(t *testing.T) {
	m, _ := fixture(t)
	m = press(m, keyPress(tea.KeyDown)) // Zebra.txt
	m = press(m, keyPress('n'))
	content := viewAt(t, m, 80, 18)
	lines := strings.Split(content, "\n")
	if strings.Contains(lines[0], theme.GlyphCaret) {
		t.Fatalf("поле переименования в верхней линии:\n%s", content)
	}
	found := false
	for _, l := range lines {
		if strings.Contains(ansi.Strip(l), "Zebra.txt"+theme.GlyphCaret) {
			found = true
		}
	}
	if !found {
		t.Fatalf("поля с кареткой в строке файла нет:\n%s", content)
	}
	// ← двигает каретку: в поле она в середине имени
	m = press(m, keyPress(tea.KeyLeft), keyPress(tea.KeyLeft), keyPress(tea.KeyLeft), keyPress(tea.KeyLeft))
	content = viewAt(t, m, 80, 18)
	if !strings.Contains(ansi.Strip(content), "Zebra"+theme.GlyphCaret+".txt") {
		t.Fatalf("каретка не в середине имени:\n%s", content)
	}
	// Enter применяет: поле исчезает
	m = press(m, keyPress(tea.KeyEnter))
	content = viewAt(t, m, 80, 18)
	if strings.Contains(content, theme.GlyphCaret) {
		t.Fatalf("поле осталось после Enter:\n%s", content)
	}
}

// Выделение файла: глиф GlyphSelect в начале строки; счётчик в нижнем
// правом углу.
func TestViewSelection(t *testing.T) {
	m, _ := fixture(t)
	// sub — первая строка (папки первыми); курсор на Zebra.txt
	m = press(m, keyPress(tea.KeyDown))
	m = press(m, keyPress(' '))
	content := viewAt(t, m, 80, 18)
	if !strings.Contains(content, theme.GlyphSelect) {
		t.Fatalf("selected glyph missing:\n%s", content)
	}
	// счётчик выделенных — оранжевый текст; проверим, что он есть (1)
	if !strings.Contains(content, "1") {
		t.Fatalf("selection count missing:\n%s", content)
	}
	// повторный пробел выделение не снимает (space — всегда одна строка);
	// снимает ctrl+space
	m = press(m, keyPress(' '))
	content = viewAt(t, m, 80, 18)
	if !strings.Contains(content, "1 sel") {
		t.Fatalf("space снял выделение:\n%s", content)
	}
	m = press(m, ctrl(' '))
	content = viewAt(t, m, 80, 18)
	if strings.Contains(content, "1 sel") {
		t.Fatalf("count still shown after deselect:\n%s", content)
	}
}

// Счётчик выделения «N sel» внизу справа: есть при выделении, нет без.
func TestViewSelCount(t *testing.T) {
	m, _ := fixture(t)
	m = press(m, keyPress(' ')) // выделить sub
	content := viewAt(t, m, 80, 18)
	if !strings.Contains(content, "1 sel") {
		t.Fatalf("view without «1 sel»:\n%s", content)
	}
	m = press(m, ctrl(' ')) // ctrl+space снимает выделение
	content = viewAt(t, m, 80, 18)
	if strings.Contains(content, "1 sel") {
		t.Fatalf("«1 sel» остался после снятия:\n%s", content)
	}
}

// Колонки: при включённых колонках строки длиннее (имя+размер выровнены).
func TestViewColumns(t *testing.T) {
	m, _ := fixture(t)
	plain := viewAt(t, m, 80, 18)
	m = press(m, keyPress('v'))        // меню колонок
	m = press(m, keyPress('s'))        // размер: вкл
	m = press(m, keyPress(tea.KeyEsc)) // закрыть меню
	withCols := viewAt(t, m, 80, 18)
	if withCols == plain {
		t.Fatal("columns did not change view")
	}
}

// Метка буфера в нижней линии: «1 copied» после Ctrl+C, «1 cut» после
// Ctrl+X; когда буфер пуст — метки нет.
func TestViewBufferMark(t *testing.T) {
	m, _ := fixture(t)
	fakeClip(t)
	m = press(m, keyPress(tea.KeyDown), keyPress(' ')) // Zebra.txt, выделить
	content := viewAt(t, m, 80, 18)
	if strings.Contains(content, "copied") {
		t.Fatalf("метка до копирования:\n%s", content)
	}
	m = press(m, ctrl('c'))
	content = viewAt(t, m, 80, 18)
	if !strings.Contains(content, "1 copied") {
		t.Fatalf("view without «1 copied»:\n%s", content)
	}
	m = press(m, ctrl('x'))
	content = viewAt(t, m, 80, 18)
	if !strings.Contains(content, "1 cut") {
		t.Fatalf("view without «1 cut»:\n%s", content)
	}
	// вставка в ту же папку ничего не переносит — вырезанное остаётся в буфере
	m = press(m, ctrl('v'))
	if content = viewAt(t, m, 80, 18); !strings.Contains(content, "1 cut") {
		t.Fatalf("метка пропала после вставки на место:\n%s", content)
	}
	// вставка в другую папку переносит — буфер пуст, метка исчезает
	m = press(m, keyPress(tea.KeyUp), keyPress(tea.KeyRight), ctrl('v')) // в sub
	content = viewAt(t, m, 80, 18)
	if strings.Contains(content, "cut") || strings.Contains(content, "copied") {
		t.Fatalf("метка после вырезания:\n%s", content)
	}
}

// Прогресс-строка: проценты когда total известен, байты когда нет;
// после итога строка исчезает.
func TestProgressLine(t *testing.T) {
	m, _ := fixture(t)
	m.prog = opProg{active: true, desc: "copying", done: 42, total: 100}
	content := viewAt(t, m, 80, 18)
	if !strings.Contains(content, "copying 42%") {
		t.Fatalf("прогресса в виде нет:\n%s", content)
	}
	m.prog = opProg{active: true, desc: "copying", done: 1234567}
	content = viewAt(t, m, 80, 18)
	if !strings.Contains(content, "copying 1.2 MiB") {
		t.Fatalf("байтовый прогресс нет:\n%s", content)
	}
	mm, _ := m.Update(opDoneMsg{desc: "copying"})
	m = mm.(model)
	content = viewAt(t, m, 80, 18)
	if strings.Contains(content, "copying") {
		t.Fatalf("прогресс остался:\n%s", content)
	}
}

// Меню Alt+C: варианты name/path видны вместо списка.
func TestViewCopyTextMenu(t *testing.T) {
	fakeClip(t)
	m, _ := fixture(t)
	m = press(m, alt('c'))
	content := viewAt(t, m, 80, 18)
	if !strings.Contains(content, "name") || !strings.Contains(content, "path") {
		t.Fatalf("варианты меню не видны:\n%s", content)
	}
}

// Меню совпадения вставки (r/s/k): replace/skip/keep both видны вместо списка.
func TestViewCollideMenu(t *testing.T) {
	m := collideSetup(t)
	m = press(m, keyPress(tea.KeyUp), keyPress(tea.KeyRight)) // в sub, где своё x.txt
	m = press(m, ctrl('v'))                                   // вставка → совпадение
	content := viewAt(t, m, 80, 18)
	for _, want := range []string{"replace", "skip", "keep both"} {
		if !strings.Contains(content, want) {
			t.Fatalf("меню совпадения без %q:\n%s", want, content)
		}
	}
}

// Вопрос «trash?» у строки: чип виден, подсказки переключаются на
// подтверждение; Esc снимает вопрос — чип исчезает.
func TestViewDeleteConfirm(t *testing.T) {
	m, _ := fixture(t)
	m = press(m, keyPress(' '), keyPress('x')) // X — только выделенное
	content := viewAt(t, m, 80, 18)
	if !strings.Contains(content, "trash?") {
		t.Fatalf("вид без «trash?»:\n%s", content)
	}
	if !strings.Contains(content, "confirm") {
		t.Fatalf("подсказки без confirm:\n%s", content)
	}
	m = press(m, keyPress(tea.KeyEsc))
	content = viewAt(t, m, 80, 18)
	if strings.Contains(content, "trash?") {
		t.Fatalf("чип всё ещё после esc:\n%s", content)
	}
}

// Список рисуется в отсортированном порядке: порядок строк следует
// sortKey, а не порядку чтения каталога.
func TestViewSortOrder(t *testing.T) {
	dir := t.TempDir()
	for name, size := range map[string]int{"a.txt": 9, "b.txt": 1, "c.txt": 5} {
		if err := os.WriteFile(filepath.Join(dir, name), make([]byte, size), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	m := newModel(theme.New(), dir, filepath.Join(t.TempDir(), "out"))
	line := func(content, name string) int {
		for i, l := range strings.Split(content, "\n") {
			if strings.Contains(ansi.Strip(l), name) {
				return i
			}
		}
		return -1
	}
	byName := func(content string) bool {
		return line(content, "a.txt") < line(content, "b.txt") && line(content, "b.txt") < line(content, "c.txt")
	}
	content := viewAt(t, m, 80, 18)
	if !byName(content) {
		t.Fatalf("default order not by name:\n%s", content)
	}
	// размер по умолчанию — сначала больше: a (9) > c (5) > b (1)
	m = press(m, keyPress('s'))
	m = press(m, keyPress(tea.KeyDown)) // size
	m = press(m, keyPress(tea.KeyEnter))
	content = viewAt(t, m, 80, 18)
	if line(content, "a.txt") > line(content, "c.txt") || line(content, "c.txt") > line(content, "b.txt") {
		t.Fatalf("size order wrong (want bigger first):\n%s", content)
	}
	// Shift — обратно: сначала меньше
	m = press(m, keyPress('s'), tea.KeyPressMsg{Code: 's', Mod: tea.ModShift})
	content = viewAt(t, m, 80, 18)
	if line(content, "b.txt") > line(content, "c.txt") || line(content, "c.txt") > line(content, "a.txt") {
		t.Fatalf("shift+s order wrong (want smaller first):\n%s", content)
	}
}

// Отступ: у всех колонка глифа в один знак (у невыделенных — пробел);
// имена не сдвигаются ни от курсора, ни от выделения. У строки под курсором своего глифа нет; папка — с «/».
func TestViewCursorGlyph(t *testing.T) {
	m, _ := fixture(t)
	m = press(m, keyPress(' '))         // выделить строку 0 (sub), курсор на ней
	m = press(m, keyPress(tea.KeyDown)) // курсор на строку 1 (Zebra.txt)
	content := viewAt(t, m, 80, 18)
	var cursorLine, selLine, plainLine string
	for _, l := range strings.Split(content, "\n") {
		plain := ansi.Strip(l)
		switch {
		case strings.Contains(plain, "Zebra"):
			cursorLine = plain
		case strings.Contains(plain, "sub"):
			selLine = plain
		case strings.Contains(plain, "apple"):
			plainLine = plain
		}
	}
	if !strings.HasPrefix(cursorLine, " Zebra.txt") {
		t.Fatalf("строка под курсором: %q", cursorLine)
	}
	if !strings.HasPrefix(selLine, theme.GlyphSelect+"sub/") {
		t.Fatalf("отмеченная строка: %q", selLine)
	}
	if !strings.HasPrefix(plainLine, " apple.txt") {
		t.Fatalf("обычная строка: %q", plainLine)
	}
	// курсор под отметкой: глиф внутри инверсии, имя на том же месте
	m = press(m, keyPress(tea.KeyUp))
	for _, l := range strings.Split(viewAt(t, m, 80, 18), "\n") {
		if plain := ansi.Strip(l); strings.Contains(plain, "sub") && !strings.HasPrefix(plain, theme.GlyphSelect+"sub/") {
			t.Fatalf("курсор на отмеченной строке: %q", plain)
		}
	}
}

// Цвета строк: курсор — чёрный текст на белом (настоящая инверсия),
// выделение — подложка ListSelBg и глиф, папка — синяя, «/» жирный; чистого белого
// текста нет.
func TestViewListColors(t *testing.T) {
	m, _ := fixture(t)
	m = press(m, keyPress(' '))         // выделить sub (курсор на ней)
	m = press(m, keyPress(tea.KeyDown)) // курсор на Zebra.txt
	lines := map[string]string{}
	for _, l := range strings.Split(viewAt(t, m, 80, 18), "\n") {
		for _, n := range []string{"sub/", "Zebra.txt", "apple.txt"} {
			if strings.Contains(ansi.Strip(l), n) {
				lines[n] = l
			}
		}
	}
	if !strings.Contains(lines["Zebra.txt"], "38;2;0;0;0") || !strings.Contains(lines["Zebra.txt"], "48;2;255;255;255") {
		t.Fatalf("курсор не инверсия: %q", lines["Zebra.txt"])
	}
	if !strings.Contains(lines["sub/"], "48;2;42;42;42") || !strings.Contains(lines["sub/"], theme.GlyphSelect) {
		t.Fatalf("выделение без подложки или глифа: %q", lines["sub/"])
	}
	// жирный только «/»: имя папки — без жирности
	if !strings.Contains(lines["sub/"], "1;38;2;92;157;255;48;2;42;42;42m/") {
		t.Fatalf("«/» не жирный: %q", lines["sub/"])
	}
	if strings.Contains(lines["sub/"], "1;48;2;42;42;42msub") || strings.Contains(lines["sub/"], "1msub") {
		t.Fatalf("имя папки жирное: %q", lines["sub/"])
	}
	// имя папки — синее (Folder)
	if !strings.Contains(lines["sub/"], "38;2;92;157;255;48;2;42;42;42msub") {
		t.Fatalf("имя папки не синее: %q", lines["sub/"])
	}
	// файл — самый яркий серый
	if !strings.Contains(lines["apple.txt"], "38;2;208;208;208mapple.txt") {
		t.Fatalf("файл не Gray[3]: %q", lines["apple.txt"])
	}
	for _, n := range []string{"sub/", "apple.txt"} {
		if strings.Contains(lines[n], "38;2;255;255;255") {
			t.Fatalf("белый текст: %q", lines[n])
		}
	}
}

// Колонки не выходят за ширину окна: строка с колонками ровно в ширину,
// на любой ширине; колонка сортировки видна, даже если в V выключена.
func TestViewColumnsFit(t *testing.T) {
	m, _ := fixture(t)
	m = press(m, keyPress('s'), keyPress('s')) // сортировка по размеру
	if m.cols.size || !m.shownCols().size {
		t.Fatalf("колонка сортировки: cols=%+v shown=%+v", m.cols, m.shownCols())
	}
	m = press(m, keyPress('v'), keyPress('m'), keyPress(tea.KeyEsc)) // + дата
	for _, w := range []int{20, 40, 80} {
		for _, l := range strings.Split(viewAt(t, m, w, 18), "\n") {
			if got := ansi.StringWidth(l); got > w {
				t.Fatalf("ширина %d: строка %d знаков: %q", w, got, ansi.Strip(l))
			}
		}
	}
	// в строке файла — округлённый размер и он у правого края
	for _, l := range strings.Split(viewAt(t, m, 60, 18), "\n") {
		p := ansi.Strip(l)
		if strings.Contains(p, "apple.txt") && !strings.Contains(p, "  1  ") {
			t.Fatalf("размер apple.txt: %q", p)
		}
	}
}

// Индикатор сортировки — в верхней линии левее позиции: ключ («A-z» для
// имени) и стрелка направления.
func TestViewSortIndicator(t *testing.T) {
	m, _ := fixture(t)
	top := func() string { return ansi.Strip(strings.Split(viewAt(t, m, 80, 18), "\n")[0]) }
	if l := top(); !strings.Contains(l, " A-z "+theme.GlyphAsc+" ─ 1/3 ─") {
		t.Fatalf("нет индикатора A-z ⬆ левее позиции: %q", l)
	}
	m = press(m, keyPress('s'), keyPress('s'))
	if l := top(); !strings.Contains(l, " size "+theme.GlyphDesc+" ─ 1/3 ─") {
		t.Fatalf("нет индикатора size ↓: %q", l)
	}
	if w := ansi.StringWidth(strings.Split(viewAt(t, m, 30, 18), "\n")[0]); w > 30 {
		t.Fatalf("верхняя линия шире окна: %d", w)
	}
}

// В kitty стрелка сортировки — картинка: пока её нет у терминала — знак,
// после доставки — заполнитель картинки в одну клетку; ширина верхней
// линии не меняется. Признаки kitty убраны: иначе каждый кадр заново
// спрашивает размер клетки у терминала, а у go test его нет (0×0), и
// заданный тестом размер теряется.
func TestViewSortArrowPicture(t *testing.T) {
	t.Setenv("KITTY_WINDOW_ID", "")
	t.Setenv("TERM", "")
	m, _ := fixture(t)
	m.cw, m.ch = 10, 20
	cmd := m.syncPics()
	if cmd == nil {
		t.Fatal("картинки не отправляются")
	}
	top := func() string { return strings.Split(viewAt(t, m, 60, 18), "\n")[0] }
	before := top()
	if !strings.Contains(ansi.Strip(before), "A-z "+theme.GlyphAsc) {
		t.Fatalf("до доставки — знак: %q", ansi.Strip(before))
	}
	mm, _ := m.Update(cmd()) // tea.RawMsg — картинки дошли
	m = mm.(model)
	after := top()
	if strings.Contains(ansi.Strip(after), theme.GlyphAsc) || !strings.Contains(after, "\U0010EEEE") {
		t.Fatalf("после доставки — картинка: %q", after)
	}
	if ansi.StringWidth(after) != ansi.StringWidth(before) {
		t.Fatalf("ширина линии: %d, было %d", ansi.StringWidth(after), ansi.StringWidth(before))
	}
}

// Меню совпадения показывает, что совпало; круглые глифы — только в меню
// колонок V.
func TestViewMenuGlyphs(t *testing.T) {
	m := collideSetup(t)
	m = press(m, keyPress(tea.KeyUp), keyPress(tea.KeyRight), ctrl('v'))
	content := ansi.Strip(viewAt(t, m, 60, 18))
	if !strings.Contains(content, "x.txt exists") || !strings.Contains(content, "r replace") {
		t.Fatalf("меню совпадения:\n%s", content)
	}
	m = press(m, keyPress(tea.KeyEsc), keyPress('s'))
	content = ansi.Strip(viewAt(t, m, 60, 18))
	if strings.ContainsAny(content, theme.GlyphActive+theme.GlyphInactive) || !strings.Contains(content, "n name") {
		t.Fatalf("глифы в меню сортировки:\n%s", content)
	}
	m = press(m, keyPress(tea.KeyEsc), keyPress('v'))
	content = ansi.Strip(viewAt(t, m, 60, 18))
	if !strings.Contains(content, "s "+theme.GlyphInactive+" size") {
		t.Fatalf("нет глифов в меню V:\n%s", content)
	}
}

// В широком терминале строки не тянутся до края: не шире blockW.
func TestViewBlockWidth(t *testing.T) {
	m, _ := fixture(t)
	for _, l := range strings.Split(viewAt(t, m, 200, 18), "\n") {
		if w := ansi.StringWidth(l); w > blockW {
			t.Fatalf("строка шириной %d > %d: %q", w, blockW, ansi.Strip(l))
		}
	}
}

// Пока фокус в поле поиска, строка списка не отмечена курсором; после ↓ —
// отмечена.
func TestViewNoCursorWhileFiltering(t *testing.T) {
	m, _ := fixture(t)
	m = press(m, tea.KeyPressMsg{Code: 'f', Mod: tea.ModCtrl})
	if !m.filterInput {
		t.Fatal("ctrl+f не открыл поиск")
	}
	inv := "48;2;255;255;255"
	if v := viewAt(t, m, 80, 18); strings.Contains(v, inv) {
		t.Fatal("курсор в списке во время ввода поиска")
	}
	m = press(m, keyPress(tea.KeyDown))
	if v := viewAt(t, m, 80, 18); !strings.Contains(v, inv) {
		t.Fatal("после ↓ курсора в списке нет")
	}
}
