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
		case nil:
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

// treeText — строки дерева без цветов и хвостовых пробелов.
func treeText(m model) []string {
	var out []string
	for _, r := range m.treeRows(m.st, m.layout()) {
		if s := strings.TrimRight(ansi.Strip(r), " "); s != "" {
			out = append(out, s)
		}
	}
	return out
}

// Вид: папки сверху и с «/», заметки без .md, скрытых и .lagezentrum нет,
// ссылка на папку — папка.
func TestTreeView(t *testing.T) {
	m := treeModel(t, treeBase(t))
	want := []string{" Папка/", " ссылка/", " я/", " а", " Б", " журнал.brht", " фото.png"}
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
	if got := treeText(treeModel(t, e)); !slices.Equal(got, []string{" empty"}) {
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
	if got := treeText(m); !slices.Equal(got[:4], []string{" Папка/", "   Вложенная/", "   внутри", " ссылка/"}) {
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
	if !m.tree.open["ссылка"] || !slices.Contains(treeText(m), "   внутри") {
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
	if got := treeText(m2); !slices.Contains(got, "     глубоко") {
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
