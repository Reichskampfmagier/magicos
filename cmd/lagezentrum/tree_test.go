package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"magicos/internal/theme"
)

// treeBase — база для дерева:
//
//	.lagezentrum/  .скрытая.md  Б.md  а.md  журнал.brht  фото.png
//	Папка/ (внутри.md, Вложенная/ (глубоко.md))  ссылка/ → Папка  я/
func treeBase(t *testing.T) string {
	t.Helper()
	b := filepath.Join(t.TempDir(), "база")
	for _, d := range []string{MarkerDir, "Папка/Вложенная", "я"} {
		if err := os.MkdirAll(filepath.Join(b, d), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range []string{".скрытая.md", "Б.md", "а.md", "журнал.brht", "фото.png", "Папка/внутри.md", "Папка/Вложенная/глубоко.md"} {
		os.WriteFile(filepath.Join(b, f), []byte("x\n"), 0o600)
	}
	os.Symlink("Папка", filepath.Join(b, "ссылка"))
	return b
}

// treeModel — модель с открытой базой и прочитанным деревом, фокус — на
// дереве.
func treeModel(t *testing.T, base string) model {
	t.Helper()
	m := sized(settings{}, 80, 14)
	m.base, m.tree, m.focus = base, loadTree(base), focusTree
	dirs := []string{""}
	for d := range m.tree.open {
		dirs = append(dirs, d)
	}
	return drive(t, m, readTree(base, dirs...)())
}

// drive — сообщение в модель; её команды выполняются сразу, по порядку.
// Тик мигания не выполняется: он перезапускает себя, пока поле открыто.
func drive(t *testing.T, m model, msg tea.Msg) model {
	t.Helper()
	mm, cmd := m.Update(msg)
	m = mm.(model)
	var run func(tea.Cmd)
	run = func(c tea.Cmd) {
		if c == nil {
			return
		}
		switch r := c().(type) {
		case nil, blinkMsg:
		case tea.BatchMsg:
			for _, c := range r {
				run(c)
			}
		default:
			mm, next := m.Update(r)
			m = mm.(model)
			run(next)
		}
	}
	run(cmd)
	return m
}

// treeText — строки дерева без цветов, хвостовых пробелов и меток поля слева
// (> у курсора): вместо поля — один пробел.
func treeText(m model) []string {
	var out []string
	for _, r := range m.treeRows(m.st, m.layout()) {
		s := ansi.Strip(r)
		s = strings.TrimPrefix(strings.TrimPrefix(s, " "), theme.GlyphSelect) // клетка выделения
		for _, g := range []string{"  ", "> ", ">>", "⧐ "} {
			if rest, ok := strings.CutPrefix(s, g); ok {
				s = " " + rest
				break
			}
		}
		for _, ft := range fileTypes { // значок типа — как пустое место; у слоя он после ↑
			s = strings.Replace(strings.Replace(s, "↑ "+ft.mark.glyph()+" ", "↑ ", 1), ft.mark.glyph()+" ", "  ", 1)
		}
		if s = strings.TrimRight(s, " "); s != "" {
			out = append(out, s)
		}
	}
	return out
}

// Вид: папки сверху и с «/», заметки без .md, скрытых и .lagezentrum нет,
// ссылка на папку — папка.
func TestTreeView(t *testing.T) {
	m := treeModel(t, treeBase(t))
	want := []string{" ▸ Папка", " ▸ ссылка", " ▸ я", "   а", "   Б", "   журнал.brht", "   фото.png"}
	if got := treeText(m); !slices.Equal(got, want) {
		t.Fatalf("дерево:\n%q\nждали:\n%q", got, want)
	}
	kinds := map[string]kind{}
	for _, r := range m.tree.rows {
		kinds[r.path] = r.e.kind
	}
	if kinds["а.md"] != kindNote || kinds["журнал.brht"] != kindText || kinds["фото.png"] != kindOther {
		t.Errorf("типы: %v", kinds)
	}
	// Пустая база — «empty».
	e := filepath.Join(t.TempDir(), "пусто")
	os.MkdirAll(filepath.Join(e, MarkerDir), 0o700)
	if got := treeText(treeModel(t, e)); !slices.Equal(got, []string{"empty"}) {
		t.Errorf("пустая: %q", got)
	}
}

var (
	upKey    = tea.KeyPressMsg{Code: tea.KeyUp}
	rightKey = tea.KeyPressMsg{Code: tea.KeyRight}
	leftKey  = tea.KeyPressMsg{Code: tea.KeyLeft}
)

// Клавиши: ↑↓, → раскрывает и входит, ← сворачивает и ведёт к родителю,
// Shift+↑↓ — края, Ctrl+↑↓ — через TreeJump.
func TestTreeKeys(t *testing.T) {
	m := treeModel(t, treeBase(t))
	step := func(k tea.KeyPressMsg, want string) {
		t.Helper()
		m = drive(t, m, k)
		if m.tree.cur != want {
			t.Fatalf("после %v курсор на %q, ждали %q\n%q", k, m.tree.cur, want, treeText(m))
		}
	}
	step(downKey, "ссылка")
	step(upKey, "Папка")
	step(upKey, "Папка") // выше некуда
	step(rightKey, "Папка")
	if got := treeText(m); !slices.Equal(got[:4], []string{" ▾ Папка", "   ▸ Вложенная", "     внутри", " ▸ ссылка"}) {
		t.Fatalf("раскрыта:\n%q", got)
	}
	step(rightKey, "Папка/Вложенная") // раскрытая — внутрь
	step(rightKey, "Папка/Вложенная")
	step(rightKey, "Папка/Вложенная/глубоко.md")
	step(rightKey, "Папка/Вложенная/глубоко.md") // файл — ничего
	step(leftKey, "Папка/Вложенная")             // к родителю
	step(leftKey, "Папка/Вложенная")             // свернуть
	if m.tree.open["Папка/Вложенная"] {
		t.Fatal("не свернулась")
	}
	step(leftKey, "Папка")
	step(tea.KeyPressMsg{Code: tea.KeyDown, Mod: tea.ModShift}, "фото.png")
	step(tea.KeyPressMsg{Code: tea.KeyUp, Mod: tea.ModCtrl}, "ссылка")
	step(tea.KeyPressMsg{Code: tea.KeyUp, Mod: tea.ModShift}, "Папка")
	step(enterKey, "Папка") // Enter на папке — свернуть
	if m.tree.open["Папка"] || len(treeText(m)) != 7 {
		t.Fatalf("Enter не свернул:\n%q", treeText(m))
	}
	// Фокус в редакторе — клавиши дереву не достаются.
	m.focus = focusEditor
	step(downKey, "Папка")
}

// Длинное дерево листается за курсором; колесо листает, курсор остаётся
// в видимом.
func TestTreeScroll(t *testing.T) {
	b := filepath.Join(t.TempDir(), "база")
	os.MkdirAll(filepath.Join(b, MarkerDir), 0o700)
	for i := range 40 {
		os.WriteFile(filepath.Join(b, strings.Repeat("a", 1)+string(rune('A'+i))+".md"), nil, 0o600)
	}
	m := treeModel(t, b)
	h := m.layout().h
	for range h + 2 {
		m = drive(t, m, downKey)
	}
	rows := treeText(m)
	if len(rows) != h || m.tree.top != 3 || !strings.Contains(rows[h-1], strings.TrimSuffix(filepath.Base(m.tree.cur), ".md")) {
		t.Fatalf("top %d, курсор %q, строки %q", m.tree.top, m.tree.cur, rows)
	}
	m = drive(t, m, tea.MouseWheelMsg{X: 3, Y: 2, Button: tea.MouseWheelDown})
	if m.tree.top != 6 || m.tree.index() < 6 {
		t.Fatalf("колесо: top %d, курсор %d", m.tree.top, m.tree.index())
	}
}

// Мышь: клик выбирает строку, двойной клик раскрывает папку; клик по
// дереву переводит туда фокус.
func TestTreeMouse(t *testing.T) {
	m := treeModel(t, treeBase(t))
	m.focus = focusEditor
	click := tea.MouseClickMsg{X: 3, Y: 2, Button: tea.MouseLeft} // вторая строка — ссылка/
	m = drive(t, m, click)
	if m.focus != focusTree || m.tree.cur != "ссылка" || m.tree.open["ссылка"] {
		t.Fatalf("клик: фокус %v, курсор %q", m.focus, m.tree.cur)
	}
	m = drive(t, m, tea.MouseReleaseMsg(click))
	m = drive(t, m, click)
	if !m.tree.open["ссылка"] || !slices.Contains(treeText(m), "     внутри") {
		t.Fatalf("двойной клик не раскрыл:\n%q", treeText(m))
	}
	m.tree.click = time.Now().Add(-time.Second) // долго — не двойной
	m = drive(t, m, click)
	if !m.tree.open["ссылка"] {
		t.Fatal("медленный клик свернул")
	}
}

// Состояние — в базе: раскрытые папки и курсор переживают перезапуск.
// Исчезнувшая раскрытая папка забывается; путь за пределы базы из файла
// не принимается.
func TestTreeState(t *testing.T) {
	b := treeBase(t)
	m := treeModel(t, b)
	m = drive(t, m, rightKey)       // Папка
	m = drive(t, m, rightKey)       // → Вложенная
	m = drive(t, m, rightKey)       // раскрыть
	m = drive(t, m, downKey)        // глубоко
	m = drive(t, m, m.saveTree()()) // как при выходе
	info, err := os.Stat(filepath.Join(b, TreeFile))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("файл состояния: %v %v", info, err)
	}
	m2 := treeModel(t, b)
	if m2.tree.cur != "Папка/Вложенная/глубоко.md" || !m2.tree.open["Папка"] || !m2.tree.open["Папка/Вложенная"] {
		t.Fatalf("не восстановилось: %q %v", m2.tree.cur, m2.tree.open)
	}
	if got := treeText(m2); !slices.Contains(got, "       глубоко") {
		t.Fatalf("строки:\n%q", got)
	}

	os.RemoveAll(filepath.Join(b, "Папка", "Вложенная"))
	os.WriteFile(filepath.Join(b, TreeFile), []byte(`{"open":["Папка","Папка/Вложенная","../снаружи","/etc"],"cursor":"../x"}`), 0o600)
	m3 := treeModel(t, b)
	if m3.tree.open["Папка/Вложенная"] || m3.tree.open["../снаружи"] || m3.tree.open["/etc"] || m3.tree.cur != "" {
		t.Fatalf("лишнее в состоянии: %q %v", m3.tree.cur, m3.tree.open)
	}
	if !m3.tree.open["Папка"] {
		t.Fatal("потерялась Папка")
	}
}

// Enter на заметке открывает её в Neovim и переводит фокус в редактор;
// серый файл не открывается.
func TestTreeOpen(t *testing.T) {
	lv := newLive(t, "первая\n", 90, 14)
	lv.pump("текст", screenHas("первая"))
	os.MkdirAll(filepath.Join(lv.m.base, "Папка"), 0o700)
	os.WriteFile(filepath.Join(lv.m.base, "Папка", "вторая.md"), []byte("вторая заметка\n"), 0o600)
	os.WriteFile(filepath.Join(lv.m.base, "фото.png"), nil, 0o600)
	lv.m.tree = loadTree(lv.m.base)
	lv.update(readTree(lv.m.base, "")())
	lv.m.focus = focusTree
	lv.typ(rightKey)
	lv.pump("папка прочитана", func(m model) bool { return len(m.tree.rows) == 4 })
	lv.typ(downKey, enterKey)
	lv.pump("вторая открыта", func(m model) bool {
		return m.file == "Папка/вторая.md" && m.focus == focusEditor && screenHas("вторая заметка")(m)
	})
	lv.m.focus = focusTree
	lv.typ(tea.KeyPressMsg{Code: tea.KeyDown, Mod: tea.ModShift})
	if !strings.HasSuffix(lv.m.tree.cur, "фото.png") {
		t.Fatalf("курсор %q", lv.m.tree.cur)
	}
	lv.typ(enterKey)
	lv.settle()
	if lv.m.file != "Папка/вторая.md" || lv.m.focus != focusTree {
		t.Fatalf("серый файл открылся: %q", lv.m.file)
	}
}

// Сортировка: Ctrl+S — меню на месте дерева; буква выбирает и закрывает
// меню, с Shift — обратно; папки всегда сверху; курсор на своём файле;
// выбор — в настройках; в верхней линии — ключ и стрелка.
func TestTreeSort(t *testing.T) {
	b := filepath.Join(t.TempDir(), "база")
	os.MkdirAll(filepath.Join(b, MarkerDir), 0o700)
	os.MkdirAll(filepath.Join(b, "я-папка"), 0o700)
	now := time.Now()
	for i, f := range []struct {
		name string
		size int
	}{{"б.md", 300}, {"а.md", 10}, {"в.md", 2000}} {
		p := filepath.Join(b, f.name)
		os.WriteFile(p, make([]byte, f.size), 0o600)
		ts := now.Add(time.Duration(i) * time.Hour) // б старше всех, в новее
		os.Chtimes(p, ts, ts)
	}
	m := treeModel(t, b)
	m = drive(t, m, downKey) // а
	ctrlS := tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl}
	m = drive(t, m, ctrlS)
	box := strings.Join(treeText(m), "\n")
	for _, want := range []string{"┌─ sort ─", "│ › n ● name", "│   s ○ size", "│   m ○ modified", "└──"} {
		if !m.tree.menu || !strings.Contains(box, want) {
			t.Fatalf("окно сортировки: нет %q\n%s", want, box)
		}
	}
	order := func(want ...string) {
		t.Helper()
		if got := treeText(m); !slices.Equal(got, want) {
			t.Fatalf("порядок %q, ждали %q", got, want)
		}
	}
	m = drive(t, m, tea.KeyPressMsg{Code: 's', Text: "s"})
	order(" ▸ я-папка", "   в", "   б", "   а") // размер: больше — выше
	if m.tree.menu || m.tree.cur != "а.md" || m.set.TreeSort != "size" {
		t.Fatalf("после выбора: меню %v, курсор %q, %q", m.tree.menu, m.tree.cur, m.set.TreeSort)
	}
	if top := ansi.Strip(m.treeTitle(m.st, m.layout().treeW)); !strings.Contains(top, "size ⇓") {
		t.Errorf("верхняя линия: %q", top)
	}
	m = drive(t, m, ctrlS)
	m = drive(t, m, tea.KeyPressMsg{Code: 'S', Text: "S", Mod: tea.ModShift})
	order(" ▸ я-папка", "   а", "   б", "   в")
	m = drive(t, m, ctrlS)
	m = drive(t, m, tea.KeyPressMsg{Code: 'm', Text: "m"})
	order(" ▸ я-папка", "   в", "   а", "   б") // изменён: новее — выше
	m = drive(t, m, ctrlS)
	m = drive(t, m, downKey)
	m = drive(t, m, tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.tree.menu || m.set.TreeSort != "mtime" {
		t.Fatal("Esc выбрал")
	}
	m = drive(t, m, ctrlS)
	m = drive(t, m, upKey) // курсор меню стоял на modified
	m = drive(t, m, upKey)
	m = drive(t, m, upKey)
	m = drive(t, m, enterKey) // подсвечен первый — имя
	order(" ▸ я-папка", "   а", "   б", "   в")
	if m.set.TreeSort != "" || m.set.TreeRev {
		t.Errorf("по имени: %+v", m.set)
	}
	// Русская раскладка: «ы» — S.
	m = drive(t, m, ctrlS)
	m = drive(t, m, tea.KeyPressMsg{Code: 'ы', Text: "ы", BaseCode: 's'})
	if m.set.TreeSort != "size" {
		t.Errorf("ы: %q", m.set.TreeSort)
	}
}

// Стрелка сортировки — картинкой, когда она у терминала; до цвета фона
// не уходит; линия над деревом той же ширины, что и со знаком.
func TestSortArrowPicture(t *testing.T) {
	m := sized(settings{}, 80, 14)
	m.cw, m.ch = 10, 20
	if m.syncSortPics() != nil {
		t.Fatal("стрелки ушли до цвета фона")
	}
	m.bgKnown = true
	cmd := m.syncSortPics()
	if cmd == nil {
		t.Fatal("стрелки не уходят")
	}
	m.sortPics.Delivered(cmd().(tea.RawMsg)) // обе стрелки — одним выводом
	w := m.layout().treeW
	line := m.treeTitle(m.st, w)
	if !strings.Contains(line, "\U0010EEEE") || strings.Contains(line, "⇑") {
		t.Fatalf("не картинкой: %q", ansi.Strip(line))
	}
	if got := ansi.StringWidth(line); got != w {
		t.Fatalf("ширина %d, ждали %d", got, w)
	}
	m.set.TreeRev = true
	if m.treeTitle(m.st, w) == line {
		t.Error("стрелка не сменилась")
	}
}

// Окна меню на узком дереве обрезаются по нему: рамка цела.
func TestTreeMenuNarrow(t *testing.T) {
	m := treeModel(t, treeBase(t))
	m.set.TreeW = TreeWMin
	long := []rune(strings.Repeat("длинное-имя-", 10))
	for _, open := range []func(*model){func(m *model) { m.tree.menu = true }, func(m *model) { m.tree.create = true },
		func(m *model) { m.tree.field = &field{what: "folder", text: long, pos: len(long) / 2} },
		func(m *model) { m.tree.field = &field{what: "note", text: long, pos: len(long)} }} {
		mm := m
		open(&mm)
		lines := strings.Split(mm.render(), "\n")
		for i, line := range lines[:len(lines)-1] { // последняя — подсказки

			if w := ansi.StringWidth(line); w != mm.width {
				t.Fatalf("строка %d шириной %d: %q", i, w, ansi.Strip(line))
			}
		}
	}
}

// Окна меню — у строки курсора: под ней с отступом её имени; у нижнего
// края — над ней; курсора нет — у открытого файла.
func TestTreeMenuPlace(t *testing.T) {
	m := treeModel(t, treeBase(t))
	top := func(m model) (int, int) {
		for y, r := range treeText(m) {
			if x := strings.Index(r, "┌"); x >= 0 {
				return len([]rune(r[:x])), y
			}
		}
		t.Fatalf("нет окна: %q", treeText(m))
		return 0, 0
	}
	m = at(t, m, "ссылка") // вторая строка
	m.tree.menu = true
	if x, y := top(m); y != 2 || x != 1 {
		t.Errorf("под второй строкой: x %d y %d", x, y)
	}
	m = at(t, m, "фото.png") // последняя (седьмая) — снизу места нет
	if _, y := top(m); y != 6-6 {
		t.Errorf("над последней: y %d", y)
	}
	m.tree.cur, m.file = "", "а.md"
	m.tree.menu, m.tree.create = false, true
	if _, y := top(m); y != 4 {
		t.Errorf("у открытого файла (четвёртая строка): y %d", y)
	}
}

// Папка — той же яркости, что заметка; курсор — тусклым фоном без
// инверсии, одинаково с фокусом и без.
func TestTreeLineStyle(t *testing.T) {
	m := treeModel(t, treeBase(t))
	st := m.st
	row := func(name string) treeRow {
		for _, r := range m.tree.rows {
			if r.e.name == name {
				return r
			}
		}
		t.Fatalf("нет строки %q", name)
		return treeRow{}
	}
	if d, f := m.treeLine(st, row("Папка"), 30, false), m.treeLine(st, row("Б.md"), 30, false); !strings.HasPrefix(ansi.Strip(d), " ") ||
		lineFg(d, "Папка") != lineFg(f, "Б") {
		t.Errorf("папка не как заметка:\n%q\n%q", d, f)
	}
	m.focus = focusTree
	on := m.treeLine(st, row("Б.md"), 30, true)
	m.focus = focusEditor
	off := m.treeLine(st, row("Б.md"), 30, true)
	bg := ansi.Style{}.BackgroundColor(st.Tint[theme.Inactive]).String()
	bg = bg[2 : len(bg)-1] // параметры SGR без ESC[ и m
	if !strings.Contains(on, bg) || strings.Contains(on, "7m") || on != off {
		t.Errorf("курсор:\nв фокусе %q\nбез %q", on, off)
	}
}

// lineFg — escape-последовательность прямо перед текстом s в строке.
func lineFg(line, s string) string {
	i := strings.Index(line, s)
	if i < 0 {
		return ""
	}
	j := strings.LastIndex(line[:i], "\x1b[")
	if j < 0 {
		return ""
	}
	return line[j:i]
}

// Курсор — под мышью, без клика; ниже строк остаётся, где был; открыт
// вопрос — не двигается; ушла в редактор — курсора нет.
func TestTreeHover(t *testing.T) {
	m := treeModel(t, treeBase(t))
	m.focus, m.hover = focusEditor, focusEditor
	hover := func(x, y int) { t.Helper(); m = drive(t, m, tea.MouseMotionMsg{X: x, Y: y}) }
	marked := func() (out []int) {
		for i, r := range m.treeBody(m.st, m.layout()) {
			if strings.HasPrefix(ansi.Strip(r), " > ") {
				out = append(out, i)
			}
		}
		return out
	}
	if got := marked(); got != nil {
		t.Fatalf("без фокуса курсор на %v", got)
	}
	hover(4, 3) // зашла в дерево — сразу и фокус, и курсор
	if got := marked(); !slices.Equal(got, []int{2}) || m.tree.cur != "я" {
		t.Fatalf("под мышью: %v %q", got, m.tree.cur)
	}
	hover(4, 5)
	if m.tree.cur != "Б.md" {
		t.Fatalf("дальше: %q", m.tree.cur)
	}
	hover(4, 10) // пусто
	if m.tree.cur != "Б.md" {
		t.Fatalf("ниже строк: %q", m.tree.cur)
	}
	m = drive(t, m, altX)
	hover(4, 1)
	if m.tree.cur != "Б.md" || m.tree.confirm != "Б.md" {
		t.Fatalf("вопрос: курсор %q, про %q", m.tree.cur, m.tree.confirm)
	}
	m = drive(t, m, esc)
	hover(m.layout().editX+5, 5)
	if got := marked(); got != nil || m.focus != focusEditor {
		t.Fatalf("в редакторе курсор на %v", got)
	}
}

// Заметку открыли, мышь осталась над деревом: дрогнула на той же строке —
// фокус в редакторе, ушла на другую — снова дерево и курсор под мышью.
func TestTreeHoverAfterOpen(t *testing.T) {
	lv := newLive(t, "текст\n", 80, 14)
	os.WriteFile(filepath.Join(lv.m.base, "а.md"), nil, 0o600)
	lv.m.open = true
	lv.m.tree = loadTree(lv.m.base)
	lv.update(readTree(lv.m.base, "")())
	lv.pump("вкладка", tabsAre("n.md", "n.md"))
	lv.update(tea.MouseMotionMsg{X: 4, Y: 2})
	for range 2 {
		lv.update(tea.MouseClickMsg{X: 4, Y: 2, Button: tea.MouseLeft})
		lv.update(tea.MouseReleaseMsg{X: 4, Y: 2, Button: tea.MouseLeft})
	}
	lv.pump("открыта", func(m model) bool { return m.file == "а.md" })
	if lv.m.focus != focusEditor {
		t.Fatal("фокус не в редакторе")
	}
	lv.update(tea.MouseMotionMsg{X: 6, Y: 2})
	if lv.m.focus != focusEditor {
		t.Fatal("мышь дрогнула — фокус сбился")
	}
	lv.update(tea.MouseMotionMsg{X: 6, Y: 1})
	if lv.m.focus != focusTree || lv.m.tree.cur != "n.md" {
		t.Fatalf("курсор завис: фокус %v, курсор %q", lv.m.focus, lv.m.tree.cur)
	}
}
