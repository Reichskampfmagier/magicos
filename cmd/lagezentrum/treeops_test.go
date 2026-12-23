package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

var (
	ctrlA = tea.KeyPressMsg{Code: 'a', Mod: tea.ModCtrl}
	ctrlN = tea.KeyPressMsg{Code: 'n', Mod: tea.ModCtrl}
	ctrlX = tea.KeyPressMsg{Code: 'x', Mod: tea.ModCtrl}
	ctrlV = tea.KeyPressMsg{Code: 'v', Mod: tea.ModCtrl}
	ctrlZ = tea.KeyPressMsg{Code: 'z', Mod: tea.ModCtrl}
	altX  = tea.KeyPressMsg{Code: 'x', Mod: tea.ModAlt}
)

// at — курсор дерева на путь p.
func at(t *testing.T, m model, p string) model {
	t.Helper()
	for i, r := range m.tree.rows {
		if r.path == p {
			m.tree.cur = p
			_ = i
			return m
		}
	}
	t.Fatalf("нет строки %q в %q", p, treeText(m))
	return m
}

func dkeys(t *testing.T, m model, ks ...tea.KeyPressMsg) model {
	t.Helper()
	for _, k := range ks {
		m = drive(t, m, k)
	}
	return m
}

func journalLen(base string) int {
	j, _ := loadJournal(base)
	return len(j.Records)
}

// Создание: Ctrl+A — меню note · folder; имя — полем в дереве; заметка
// получает .md; новое — в папке под курсором или в папке файла под
// курсором; плохое имя — ошибка словом, поле остаётся; отмена — удаляет.
func TestTreeCreate(t *testing.T) {
	b := treeBase(t)
	m := treeModel(t, b)
	m = at(t, m, "Папка")
	m = dkeys(t, m, ctrlA)
	box := strings.Join(treeText(m), "\n")
	if !m.tree.create || !strings.Contains(box, "┌─ new ─") || !strings.Contains(box, "│ › n note") || !strings.Contains(box, "│   f folder") || strings.ContainsAny(box, "○●") {
		t.Fatalf("окно создания:\n%s", box)
	}
	m = dkeys(t, m, tea.KeyPressMsg{Code: 'n', Text: "n"})
	if m.tree.field == nil || m.tree.field.dir != "Папка" || !m.tree.open["Папка"] {
		t.Fatalf("поле: %+v", m.tree.field)
	}
	m = dkeys(t, m, txt("новая")...)
	// Поле — окном под строкой курсора, строки дерева на месте.
	if got := treeText(m); got[0] != " ▾ Папка" || !strings.HasPrefix(got[1], "┌─ note ─") || !strings.HasPrefix(got[2], "│   новая▏") {
		t.Fatalf("поле не окном у строки: %q", got)
	}
	m = dkeys(t, m, enterKey)
	if !has(t, filepath.Join(b, "Папка", "новая.md")) || m.tree.cur != "Папка/новая.md" || m.tree.field != nil {
		t.Fatalf("заметка: курсор %q, ошибка %q", m.tree.cur, m.err)
	}
	// Папка — рядом с файлом под курсором; плохие имена.
	m = at(t, m, "а.md")
	m = dkeys(t, m, ctrlA, tea.KeyPressMsg{Code: 'а', Text: "а", BaseCode: 'f'}) // русская раскладка
	if m.tree.field == nil || m.tree.field.what != "folder" || m.tree.field.dir != "" {
		t.Fatalf("папка: %+v", m.tree.field)
	}
	for _, bad := range []string{".скрытая", "a/b", "я"} {
		m.tree.field.text, m.tree.field.pos = []rune(bad), len([]rune(bad))
		m = dkeys(t, m, enterKey)
		if bad != "я" && (m.err == "" || m.tree.field == nil) {
			t.Errorf("%q: без ошибки", bad)
		}
	}
	if m.err == "" || m.tree.field != nil || !strings.Contains(m.err, "exists") {
		t.Fatalf("существующее имя: %q", m.err)
	}
	m = dkeys(t, m, ctrlA, tea.KeyPressMsg{Code: 'f', Text: "f"})
	m = dkeys(t, m, txt("Новая")...)
	m = dkeys(t, m, enterKey)
	if st, err := os.Stat(filepath.Join(b, "Новая")); err != nil || !st.IsDir() || m.err != "" {
		t.Fatalf("папка не создана: %v %q", err, m.err)
	}
	// Esc — без создания.
	m = dkeys(t, m, ctrlA, tea.KeyPressMsg{Code: 'f', Text: "f"})
	m = dkeys(t, m, txt("не-надо")...)
	m = dkeys(t, m, tea.KeyPressMsg{Code: tea.KeyEscape})
	if has(t, filepath.Join(b, "не-надо")) || m.tree.field != nil {
		t.Fatal("Esc создал")
	}
	// Отмена — по одному действию с конца.
	m = dkeys(t, m, ctrlZ)
	if has(t, filepath.Join(b, "Новая")) {
		t.Fatal("папка не отменена")
	}
	m = dkeys(t, m, ctrlZ)
	if has(t, filepath.Join(b, "Папка", "новая.md")) || slices.Contains(treeText(m), "   новая") {
		t.Fatal("заметка не отменена")
	}
	m = dkeys(t, m, ctrlZ)
	if m.err != "nothing to undo" {
		t.Errorf("пустой журнал: %q", m.err)
	}
}

// Переименование: Ctrl+N — поле с именем (у заметки без .md); пустое или
// то же — ничего; отмена возвращает имя.
func TestTreeRename(t *testing.T) {
	b := treeBase(t)
	m := treeModel(t, b)
	m = at(t, m, "а.md")
	m = dkeys(t, m, ctrlN)
	if f := m.tree.field; f == nil || string(f.text) != "а" || f.what != "rename" {
		t.Fatalf("поле: %+v", f)
	}
	if got := strings.Join(treeText(m), "\n"); !strings.Contains(got, "┌─ rename ─") || !strings.Contains(got, "│   а▏") || !strings.Contains(got, "   а\n") {
		t.Fatalf("окно переименования:\n%s", got)
	}
	m = dkeys(t, m, clearKey)
	m = dkeys(t, m, txt("другое")...)
	m = dkeys(t, m, enterKey)
	if !has(t, filepath.Join(b, "другое.md")) || has(t, filepath.Join(b, "а.md")) || m.tree.cur != "другое.md" {
		t.Fatalf("не переименовано: %q %q", m.tree.cur, m.err)
	}
	m = dkeys(t, m, ctrlN, enterKey) // то же имя
	m = dkeys(t, m, ctrlN, clearKey, enterKey)
	if journalLen(b) != 1 || !has(t, filepath.Join(b, "другое.md")) {
		t.Fatal("пустое или то же имя что-то сделало")
	}
	m = at(t, m, "Папка")
	m = dkeys(t, m, ctrlN)
	m = dkeys(t, m, txt("2")...)
	m = dkeys(t, m, enterKey)
	if !has(t, filepath.Join(b, "Папка2", "внутри.md")) {
		t.Fatal("папка не переименована")
	}
	m = dkeys(t, m, ctrlZ, ctrlZ)
	if !has(t, filepath.Join(b, "а.md")) || !has(t, filepath.Join(b, "Папка", "внутри.md")) {
		t.Fatal("не отменено")
	}
}

// Удаление: Alt+X — «delete?» у строки; второй Alt+X ничего не меняет;
// другая клавиша — снимает вопрос; Enter — в корзину базы, курсор на
// соседней строке; Ctrl+Z — на место.
func TestTreeDelete(t *testing.T) {
	b := treeBase(t)
	m := treeModel(t, b)
	m = at(t, m, "Б.md")
	m = dkeys(t, m, altX)
	if !strings.Contains(strings.Join(treeText(m), "\n"), "delete?") {
		t.Fatalf("нет вопроса: %q", treeText(m))
	}
	m = dkeys(t, m, downKey)
	if m.tree.confirm != "" || m.tree.cur != "Б.md" || !has(t, filepath.Join(b, "Б.md")) {
		t.Fatal("другая клавиша не только сняла вопрос")
	}
	m = dkeys(t, m, altX, altX, enterKey)
	if has(t, filepath.Join(b, "Б.md")) || !has(t, filepath.Join(b, TrashDir, "files", "Б.md")) || m.tree.cur != "журнал.brht" {
		t.Fatalf("удаление: курсор %q, ошибка %q", m.tree.cur, m.err)
	}
	m = at(t, m, "Папка")
	m = dkeys(t, m, altX, enterKey)
	if has(t, filepath.Join(b, "Папка")) {
		t.Fatal("папка не удалена")
	}
	m = dkeys(t, m, ctrlZ, ctrlZ)
	if !has(t, filepath.Join(b, "Б.md")) || !has(t, filepath.Join(b, "Папка", "внутри.md")) {
		t.Fatal("не вернулось")
	}
	if f, _ := trashed(t, b); f != 0 {
		t.Errorf("в корзине осталось %d", f)
	}
}

// Перенос: Ctrl+X — подложка у строки, Ctrl+V — в папку под курсором;
// та же папка — ничего; Esc снимает вырезанное; мышью — перетащить на
// папку, на файл (в его папку), ниже строк (в корень); отмена.
func TestTreeMove(t *testing.T) {
	b := treeBase(t)
	m := treeModel(t, b)
	m = at(t, m, "а.md")
	m = dkeys(t, m, ctrlX)
	if !slices.Equal(m.tree.cut, []string{"а.md"}) {
		t.Fatal("не вырезано")
	}
	m = dkeys(t, m, ctrlV) // та же папка
	if !has(t, filepath.Join(b, "а.md")) || journalLen(b) != 0 {
		t.Fatal("перенос на место")
	}
	m = dkeys(t, m, ctrlX, tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.tree.cut != nil {
		t.Fatal("Esc не снял")
	}
	m = dkeys(t, m, ctrlX)
	m = at(t, m, "я")
	m = dkeys(t, m, ctrlV)
	if !has(t, filepath.Join(b, "я", "а.md")) || m.tree.cur != "я/а.md" || !m.tree.open["я"] {
		t.Fatalf("Ctrl+V: %q %q", m.tree.cur, m.err)
	}
	// Мышь: Б (строка) — на «Папка/» (первая строка).
	row := func(p string) int {
		for i, r := range m.tree.rows {
			if r.path == p {
				return i + 1 - m.tree.top
			}
		}
		t.Fatalf("нет %q", p)
		return 0
	}
	y := row("Б.md")
	m = drive(t, m, tea.MouseClickMsg{X: 3, Y: y, Button: tea.MouseLeft})
	m = drive(t, m, tea.MouseMotionMsg{X: 3, Y: row("Папка"), Button: tea.MouseLeft})
	if !m.tree.drag {
		t.Fatal("не тащится")
	}
	m = drive(t, m, tea.MouseReleaseMsg{X: 3, Y: row("Папка"), Button: tea.MouseLeft})
	if !has(t, filepath.Join(b, "Папка", "Б.md")) {
		t.Fatalf("мышью: %q", m.err)
	}
	// Из папки — ниже строк, в корень.
	m = drive(t, m, tea.MouseClickMsg{X: 5, Y: row("Папка/Б.md"), Button: tea.MouseLeft})
	below := len(m.tree.rows) - m.tree.top + 1 // первая пустая строка дерева
	if below > m.layout().h {
		t.Fatalf("дерево без пустых строк: %d строк", len(m.tree.rows))
	}
	m = drive(t, m, tea.MouseMotionMsg{X: 5, Y: below, Button: tea.MouseLeft})
	m = drive(t, m, tea.MouseReleaseMsg{X: 5, Y: below, Button: tea.MouseLeft})
	if !has(t, filepath.Join(b, "Б.md")) {
		t.Fatalf("в корень: %q", m.err)
	}
	// Отпустили на той же строке — это клик, не перенос.
	n := journalLen(b)
	m = drive(t, m, tea.MouseClickMsg{X: 3, Y: row("Б.md"), Button: tea.MouseLeft})
	m = drive(t, m, tea.MouseReleaseMsg{X: 3, Y: row("Б.md"), Button: tea.MouseLeft})
	if journalLen(b) != n {
		t.Fatal("клик перенёс")
	}
	m = dkeys(t, m, ctrlZ, ctrlZ, ctrlZ)
	if !has(t, filepath.Join(b, "а.md")) || !has(t, filepath.Join(b, "Б.md")) || has(t, filepath.Join(b, "Папка", "Б.md")) {
		t.Fatal("не отменено")
	}
	// В саму себя — отказ словом.
	m = at(t, m, "Папка")
	m = dkeys(t, m, ctrlX)
	m = at(t, m, "Папка")
	m = dkeys(t, m, rightKey)
	m = at(t, m, "Папка/Вложенная")
	m = dkeys(t, m, ctrlV)
	if m.err == "" || !has(t, filepath.Join(b, "Папка", "Вложенная")) {
		t.Fatalf("в саму себя: %q", m.err)
	}
}

// Открытый файл идёт за операцией: переименовали — Neovim пишет в новый
// файл, старого нет; удалили — буфер закрыт, автосохранение файл не
// возвращает.
func TestTreeOpsFollowOpen(t *testing.T) {
	lv := newLive(t, "первая\n", 90, 14)
	lv.pump("текст", screenHas("первая"))
	b := lv.m.base
	os.MkdirAll(filepath.Join(b, MarkerDir), 0o700)
	lv.m.tree = loadTree(b)
	lv.update(readTree(b, "")())
	lv.typ(ctrlI)
	lv.typ(txt("правка ")...) // правка ещё не сохранена
	lv.m.focus = focusTree
	lv.typ(ctrlN, clearKey)
	lv.typ(txt("новое")...)
	lv.typ(enterKey)
	lv.pump("переименовано", func(m model) bool { return m.file == "новое.md" })
	lv.m.focus = focusEditor
	lv.typ(txt("ещё ")...)
	lv.pump("сохранено в новое", func(m model) bool {
		data, _ := os.ReadFile(filepath.Join(b, "новое.md"))
		return strings.HasPrefix(string(data), "правка ещё первая")
	})
	lv.wait(AutosaveDelay + 300*1e6)
	if has(t, filepath.Join(b, "n.md")) {
		t.Fatal("старый файл вернулся")
	}
	lv.m.focus = focusTree
	lv.m.tree.cur = "новое.md"
	lv.typ(altX, enterKey)
	lv.pump("закрыт", func(m model) bool { return m.file == "" })
	lv.wait(AutosaveDelay + 300*1e6)
	if has(t, filepath.Join(b, "новое.md")) {
		t.Fatal("удалённый файл вернулся")
	}
	lv.m.focus = focusTree
	lv.typ(ctrlZ)
	lv.pump("вернулся", func(m model) bool { return has(t, filepath.Join(b, "новое.md")) })
}

var ctrlShiftZ = tea.KeyPressMsg{Code: 'z', Mod: tea.ModCtrl | tea.ModShift}

// Повтор: Ctrl+Shift+Z возвращает отменённое по одному действию, в том
// числе удаление (снова в корзину) и созданную папку; новое действие
// список повтора очищает.
func TestTreeRedo(t *testing.T) {
	b := treeBase(t)
	m := treeModel(t, b)
	m = at(t, m, "а.md")
	m = dkeys(t, m, ctrlA, tea.KeyPressMsg{Code: 'f', Text: "f"})
	m = dkeys(t, m, txt("Новая")...)
	m = dkeys(t, m, enterKey)
	m = at(t, m, "Б.md")
	m = dkeys(t, m, ctrlN, clearKey)
	m = dkeys(t, m, txt("В")...)
	m = dkeys(t, m, enterKey)
	m = at(t, m, "В.md")
	m = dkeys(t, m, altX, enterKey)
	m = dkeys(t, m, ctrlZ, ctrlZ, ctrlZ)
	if has(t, filepath.Join(b, "Новая")) || !has(t, filepath.Join(b, "Б.md")) {
		t.Fatal("не отменилось")
	}
	m = dkeys(t, m, ctrlShiftZ)
	if st, err := os.Stat(filepath.Join(b, "Новая")); err != nil || !st.IsDir() {
		t.Fatal("папка не вернулась папкой")
	}
	m = dkeys(t, m, ctrlShiftZ)
	if !has(t, filepath.Join(b, "В.md")) || has(t, filepath.Join(b, "Б.md")) {
		t.Fatal("переименование не вернулось")
	}
	m = dkeys(t, m, ctrlShiftZ)
	if has(t, filepath.Join(b, "В.md")) || !has(t, filepath.Join(b, TrashDir, "files", "В.md")) {
		t.Fatal("удаление не вернулось")
	}
	m = dkeys(t, m, ctrlShiftZ)
	if m.err != "nothing to redo" {
		t.Errorf("пустой повтор: %q", m.err)
	}
	// Вернувшееся снова отменяется; новое действие очищает повтор.
	m = dkeys(t, m, ctrlZ)
	if !has(t, filepath.Join(b, "В.md")) {
		t.Fatal("повторённое не отменилось")
	}
	m = at(t, m, "а.md")
	m = dkeys(t, m, altX, enterKey)
	m = dkeys(t, m, ctrlShiftZ)
	if m.err != "nothing to redo" || !has(t, filepath.Join(b, "В.md")) {
		t.Fatalf("после нового действия: %q", m.err)
	}
}

// Сочетания дерева из редактора: фокус переходит на дерево, и сочетание
// срабатывает там. Дерево спрятано — сочетания у редактора.
func TestTreeKeysFromEditor(t *testing.T) {
	b := treeBase(t)
	m := treeModel(t, b)
	for _, k := range []tea.KeyPressMsg{ctrlA, ctrlN, altX, tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl}, ctrlX} {
		m.focus = focusEditor
		m.tree.create, m.tree.field, m.tree.confirm, m.tree.menu, m.tree.cut = false, nil, "", false, nil
		m = dkeys(t, m, k)
		if m.focus != focusTree || !(m.tree.create || m.tree.field != nil || m.tree.confirm != "" || m.tree.menu || m.tree.cut != nil) {
			t.Errorf("%v из редактора: фокус %v", k, m.focus)
		}
	}
	m.tree.create, m.tree.field, m.tree.confirm, m.tree.menu, m.tree.cut = false, nil, "", false, nil
	m.set.HideTree = true
	m.focus = focusEditor
	m = dkeys(t, m, ctrlA)
	if m.focus != focusEditor || m.tree.create {
		t.Error("спрятанное дерево перехватило")
	}
}

// Уголки папок — картинками, когда они у терминала: строки той же
// ширины, у курсора — фон под картинкой.
func TestTreeMarkPictures(t *testing.T) {
	m := treeModel(t, treeBase(t))
	m.cw, m.ch, m.bgKnown = 10, 20, true
	cmd := m.syncMarkPics()
	if cmd == nil {
		t.Fatal("метки не уходят")
	}
	m.markPics.Delivered(cmd().(tea.RawMsg))
	rows := m.treeRows(m.st, m.layout())
	if !strings.Contains(rows[0], "\U0010EEEE") || strings.ContainsAny(rows[0], "▸→") {
		t.Fatalf("не картинкой: %q", rows[0])
	}
	lines := strings.Split(m.render(), "\n")
	for i, line := range lines[:len(lines)-1] {
		if w := ansi.StringWidth(line); w != m.width {
			t.Fatalf("строка %d шириной %d", i, w)
		}
	}
}
