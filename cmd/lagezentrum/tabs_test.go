package main

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

func ctrlDigit(d rune) tea.KeyPressMsg { return tea.KeyPressMsg{Code: d, Mod: tea.ModCtrl} }

var ctrlW = tea.KeyPressMsg{Code: 'w', Mod: tea.ModCtrl}

// tabsAre — вкладки именно такие, текущая — cur.
func tabsAre(cur string, tabs ...string) func(model) bool {
	return func(m model) bool { return m.file == cur && slices.Equal(m.tabs, tabs) }
}

// tabsText — верхняя линия над редактором без цветов.
func tabsText(m model) string {
	s, _ := m.tabsLine(m.st, m.layout().editW)
	return ansi.Strip(s)
}

// Вкладки — места под файлы: выбранный файл открывается в текущей
// вкладке, уже открытый — переход на его вкладку; Ctrl+цифра — переход, а
// вкладки с таким номером нет — новая пустая; курсор у каждого файла свой;
// клик — переход, средняя кнопка — закрыть; Ctrl+W закрывает текущую, на её
// место — соседняя; последняя закрыта — файла нет.
func TestTabs(t *testing.T) {
	lv := newLive(t, "первая\n", 100, 14)
	b := lv.m.base
	lines := "1\n2\n3\n4\n5\n"
	for _, f := range []string{"а", "б", "в"} {
		os.WriteFile(filepath.Join(b, f+".md"), []byte(f+"-текст\n"+lines), 0o600)
	}
	lv.pump("первая вкладка", tabsAre("n.md", "n.md"))
	lv.typ(ctrlDigit('2')) // второй нет — новая пустая
	lv.pump("пустая вторая", func(m model) bool { return tabsAre("", "n.md", "")(m) && m.tab == 1 })
	lv.m = lv.m.openFile("а.md")
	lv.pump("а во второй", tabsAre("а.md", "n.md", "а.md"))
	lv.typ(ctrlDigit('7')) // седьмой нет — новая пустая, третья по счёту, но седьмая
	lv.m = lv.m.openFile("б.md")
	lv.pump("б в третьей", func(m model) bool { return tabsAre("б.md", "n.md", "а.md", "б.md")(m) && m.tab == 2 })
	if got := tabsText(lv.m); !strings.Contains(got, "─ ¹n ─ ²а ─ ⁷б ─") {
		t.Fatalf("линия вкладок: %q", got)
	}
	lv.typ(downKey, downKey, downKey) // курсор б — на 4-й строке
	lv.pump("курсор в б", func(m model) bool { return m.pos[0] == 4 })
	lv.typ(ctrlDigit('2'))
	lv.pump("а", func(m model) bool { return m.file == "а.md" && screenHas("а-текст")(m) && m.pos[0] == 1 })
	lv.typ(ctrlDigit('7'))
	lv.pump("б, курсор на месте", func(m model) bool { return m.file == "б.md" && m.pos[0] == 4 })
	// Уже открытый файл — переход на его вкладку, вкладки те же.
	lv.m = lv.m.openFile("n.md")
	lv.pump("переход на n", func(m model) bool { return tabsAre("n.md", "n.md", "а.md", "б.md")(m) && m.tab == 0 })
	// Новый файл — на месте файла текущей вкладки; вернули старый — курсор
	// его на месте.
	lv.typ(ctrlDigit('7'))
	lv.pump("б", func(m model) bool { return m.file == "б.md" })
	lv.m = lv.m.openFile("в.md")
	lv.pump("в вместо б", tabsAre("в.md", "n.md", "а.md", "в.md"))
	lv.m = lv.m.openFile("б.md")
	lv.pump("б обратно", tabsAre("б.md", "n.md", "а.md", "б.md"))
	lv.settle()
	if lv.m.pos[0] != 4 {
		t.Fatalf("курсор б: в линии %v, в Neovim %v", lv.m.pos, lv.luaResult("return vim.fn.line('.')"))
	}
	// Пустую закрыли — текущая слева.
	lv.typ(ctrlDigit('9'))
	lv.pump("пустая четвёртая", func(m model) bool { return tabsAre("", "n.md", "а.md", "б.md", "")(m) && m.tab == 3 })
	lv.typ(ctrlW)
	lv.pump("пустая закрыта", func(m model) bool { return tabsAre("б.md", "n.md", "а.md", "б.md")(m) && m.tab == 2 })
	// Мышь: клик по первой — переход, средней по второй — закрыть.
	l := lv.m.layout()
	_, spans := lv.m.tabsLine(lv.m.st, l.editW)
	lv.update(tea.MouseClickMsg{X: l.editX + spans[0].x0 + 1, Y: 0, Button: tea.MouseLeft})
	lv.pump("клик", func(m model) bool { return m.file == "n.md" && m.tab == 0 })
	lv.update(tea.MouseClickMsg{X: l.editX + spans[1].x0 + 1, Y: 0, Button: tea.MouseMiddle})
	lv.pump("средняя кнопка", func(m model) bool { return tabsAre("n.md", "n.md", "б.md")(m) && m.tab == 0 })
	// Ctrl+W — текущая закрыта, справа соседняя стала текущей.
	lv.typ(ctrlW)
	lv.pump("ctrl+w", tabsAre("б.md", "б.md"))
	lv.typ(ctrlW)
	lv.pump("последняя закрыта", tabsAre(""))
	if got := tabsText(lv.m); !strings.Contains(got, "─ — ─") {
		t.Fatalf("без вкладок: %q", got)
	}
	for _, f := range []string{"n.md", "а.md", "б.md", "в.md"} {
		if !has(t, filepath.Join(b, f)) {
			t.Fatalf("закрытие вкладки удалило %s", f)
		}
	}
	// Вкладок нет — файл открывается в новой.
	lv.m = lv.m.openFile("а.md")
	lv.pump("новая с а", tabsAre("а.md", "а.md"))
}

// Номер вкладки постоянный: при двух вкладках Ctrl+4 создаёт четвёртую;
// закрыли вторую — у остальных номера прежние, Ctrl+2 создаёт вторую на
// её месте; все девять — Ctrl+цифра только переходит.
func TestTabsNumbers(t *testing.T) {
	lv := newLive(t, "первая\n", 100, 14)
	b := lv.m.base
	for k := 1; k <= 9; k++ {
		os.WriteFile(filepath.Join(b, fmt.Sprintf("%d.md", k)), nil, 0o600)
	}
	lv.pump("первая вкладка", tabsAre("n.md", "n.md"))
	lv.typ(ctrlDigit('2'))
	lv.m = lv.m.openFile("2.md")
	lv.pump("вторая", tabsAre("2.md", "n.md", "2.md"))
	lv.typ(ctrlDigit('4'))
	lv.m = lv.m.openFile("4.md")
	lv.pump("четвёртая", func(m model) bool {
		return tabsAre("4.md", "n.md", "2.md", "4.md")(m) && slices.Equal(m.nums, []int{1, 2, 4})
	})
	if got := tabsText(lv.m); !strings.Contains(got, "─ ¹n ─ ²2 ─ ⁴4 ─") {
		t.Fatalf("линия: %q", got)
	}
	lv.typ(ctrlDigit('2'), ctrlW)
	lv.pump("вторая закрыта", func(m model) bool { return tabsAre("4.md", "n.md", "4.md")(m) && slices.Equal(m.nums, []int{1, 4}) })
	lv.typ(ctrlDigit('2')) // вторая снова — между первой и четвёртой
	lv.pump("вторая снова", func(m model) bool { return slices.Equal(m.nums, []int{1, 2, 4}) && m.tab == 1 && m.file == "" })
	for k := '1'; k <= '9'; k++ {
		lv.typ(ctrlDigit(k))
		f := string(k) + ".md"
		lv.m = lv.m.openFile(f)
		lv.pump(f, func(m model) bool { return m.file == f })
	}
	if !slices.Equal(lv.m.nums, []int{1, 2, 3, 4, 5, 6, 7, 8, 9}) || lv.m.tab != 8 {
		t.Fatalf("номера %v, текущая %d", lv.m.nums, lv.m.tab)
	}
	lv.typ(ctrlDigit('3'))
	lv.pump("третья", func(m model) bool { return m.file == "3.md" && len(m.tabs) == 9 })
}

// Пустая вкладка живёт, только пока она текущая: ушли с неё — пропала.
func TestTabsEmptyVanishes(t *testing.T) {
	lv := newLive(t, "первая\n", 100, 14)
	b := lv.m.base
	os.WriteFile(filepath.Join(b, "а.md"), []byte("а\n"), 0o600)
	lv.pump("первая вкладка", tabsAre("n.md", "n.md"))
	lv.typ(ctrlDigit('2'))
	lv.pump("пустая", tabsAre("", "n.md", ""))
	lv.typ(ctrlDigit('1'))
	lv.pump("пустая пропала", func(m model) bool { return tabsAre("n.md", "n.md")(m) && m.tab == 0 })
	// Новая пустая с пустой — старая пропадает, новая одна.
	lv.typ(ctrlDigit('2'), ctrlDigit('5'))
	lv.pump("одна пустая", func(m model) bool {
		return tabsAre("", "n.md", "")(m) && m.tab == 1 && slices.Equal(m.nums, []int{1, 5})
	})
	// С пустой — на уже открытый файл (дерево): пустая пропадает.
	lv.m = lv.m.openFile("n.md")
	lv.pump("переход на n", func(m model) bool { return tabsAre("n.md", "n.md")(m) && m.tab == 0 })
	// Пустая слева от текущей — номера правее сдвигаются.
	lv.typ(ctrlDigit('2'))
	lv.m = lv.m.openFile("а.md")
	lv.pump("а", tabsAre("а.md", "n.md", "а.md"))
	lv.typ(ctrlDigit('1'), ctrlDigit('3'))
	lv.pump("пустая третья", tabsAre("", "n.md", "а.md", ""))
	l := lv.m.layout()
	_, spans := lv.m.tabsLine(lv.m.st, l.editW)
	lv.update(tea.MouseClickMsg{X: l.editX + spans[0].x0 + 1, Y: 0, Button: tea.MouseLeft})
	lv.pump("клик — пустая пропала", func(m model) bool { return tabsAre("n.md", "n.md", "а.md")(m) && m.tab == 0 })
}

// Ctrl+W при правке: правка сохраняется, вкладка закрывается.
// Ctrl+Backspace в write стирает слово.
func TestTabsCloseSaves(t *testing.T) {
	lv := newLive(t, "первая\n", 100, 14)
	b := lv.m.base
	lv.pump("вкладка", tabsAre("n.md", "n.md"))
	lv.typ(ctrlI)
	lv.typ(txt("лишнее слово")...)
	lv.typ(tea.KeyPressMsg{Code: tea.KeyBackspace, Mod: tea.ModCtrl})
	lv.typ(txt("правка ")...)
	lv.pump("набрано", screenHas("лишнее правка первая"))
	lv.typ(ctrlW)
	lv.pump("закрыта", tabsAre(""))
	if data, _ := os.ReadFile(filepath.Join(b, "n.md")); string(data) != "лишнее правка первая\n" {
		t.Fatalf("в файле: %q", data)
	}
}

// Не влезают — имена укорачиваются, дальше видны вкладки вокруг текущей;
// клавиши — цифрами-степенями.
func TestTabsNarrow(t *testing.T) {
	m := sized(settings{}, 50, 14)
	m.scr = newScreen()
	for i := range 9 {
		m.tabs = append(m.tabs, strings.Repeat("длинное", 3)+string(rune('a'+i))+".md")
		m.nums = append(m.nums, i+1)
	}
	m.tab = 8
	w := m.layout().editW
	s, spans := m.tabsLine(m.st, w)
	if ansi.StringWidth(s) != w {
		t.Fatalf("ширина %d, нужна %d: %q", ansi.StringWidth(s), w, ansi.Strip(s))
	}
	if last := spans[len(spans)-1]; last.i != 8 {
		t.Fatalf("текущая не видна: %+v", spans)
	}
	if !strings.Contains(ansi.Strip(s), "…") {
		t.Fatalf("имена не укорочены: %q", ansi.Strip(s))
	}
	m.tab = 0
	s, spans = m.tabsLine(m.st, w)
	if spans[0].i != 0 || !strings.Contains(ansi.Strip(s), "¹") {
		t.Fatalf("первая: %q", ansi.Strip(s))
	}
}

// Вкладки идут за файлами: переименовали открытый файл (текущий и нет) —
// вкладка с новым именем, правки пишутся в него; перенесли папку с
// открытым файлом — вкладка следом; удалили открытый файл — его вкладка
// закрылась, текущей стала соседняя; отменили удаление — файл на месте.
func TestTabsFollowFiles(t *testing.T) {
	lv := newLive(t, "n-текст\n", 100, 14)
	b := lv.m.base
	os.MkdirAll(filepath.Join(b, MarkerDir), 0o700)
	os.MkdirAll(filepath.Join(b, "Папка"), 0o700)
	os.WriteFile(filepath.Join(b, "а.md"), []byte("а-текст\n"), 0o600)
	os.WriteFile(filepath.Join(b, "Папка", "б.md"), []byte("б-текст\n"), 0o600)
	lv.m.tree = loadTree(b)
	lv.update(readTree(b, "")())
	lv.pump("первая вкладка", tabsAre("n.md", "n.md"))
	lv.typ(ctrlDigit('2'))
	lv.m = lv.m.openFile("а.md")
	lv.typ(ctrlDigit('3'))
	lv.m = lv.m.openFile("Папка/б.md")
	lv.pump("три вкладки", tabsAre("Папка/б.md", "n.md", "а.md", "Папка/б.md"))
	// Переименовать не текущий (а) — вкладка 2 с новым именем, текущая та же.
	rename := func(at, name string) {
		t.Helper()
		lv.m.focus = focusTree
		lv.m.tree.cur = at
		lv.typ(ctrlN, clearKey)
		lv.typ(txt(name)...)
		lv.typ(enterKey)
	}
	rename("а.md", "ая")
	lv.pump("а переименована", func(m model) bool {
		return tabsAre("Папка/б.md", "n.md", "ая.md", "Папка/б.md")(m) && m.tab == 2
	})
	// Переименовать текущий (n) с правкой — правка в новом файле.
	lv.typ(ctrlDigit('1'))
	lv.pump("n", func(m model) bool { return m.file == "n.md" })
	lv.typ(ctrlI)
	lv.typ(txt("правка ")...)
	rename("n.md", "эн")
	lv.pump("n переименована", func(m model) bool {
		return tabsAre("эн.md", "эн.md", "ая.md", "Папка/б.md")(m) && m.tab == 0
	})
	lv.m.focus = focusEditor
	lv.typ(txt("ещё ")...)
	lv.pump("правка в эн", func(m model) bool {
		data, _ := os.ReadFile(filepath.Join(b, "эн.md"))
		return string(data) == "правка ещё n-текст\n"
	})
	if has(t, filepath.Join(b, "n.md")) {
		t.Fatal("старое имя вернулось")
	}
	// Перенести папку с открытым файлом — вкладка следом.
	rename("Папка", "Другая")
	lv.pump("папка переименована", tabsAre("эн.md", "эн.md", "ая.md", "Другая/б.md"))
	lv.typ(ctrlDigit('3'))
	lv.pump("б по новому пути", func(m model) bool { return m.file == "Другая/б.md" && screenHas("б-текст")(m) })
	// Удалить текущий — вкладка закрыта, текущая — соседняя слева (крайняя).
	lv.m.focus = focusTree
	lv.m.tree.cur = "Другая/б.md"
	lv.typ(altX, enterKey)
	lv.pump("б удалена", func(m model) bool {
		return tabsAre("ая.md", "эн.md", "ая.md")(m) && m.tab == 1 && screenHas("а-текст")(m)
	})
	// Удалить не текущий — его вкладка закрыта, текущая та же.
	lv.m.focus = focusTree
	lv.m.tree.cur = "эн.md"
	lv.typ(altX, enterKey)
	lv.pump("эн удалена", func(m model) bool { return tabsAre("ая.md", "ая.md")(m) && slices.Equal(m.nums, []int{2}) })
	lv.wait(AutosaveDelay + 300*time.Millisecond)
	if has(t, filepath.Join(b, "эн.md")) || has(t, filepath.Join(b, "Другая", "б.md")) {
		t.Fatal("удалённый файл вернулся")
	}
}

// Вкладки переживают перезапуск: номера и текущая — как были. Пустая
// вкладка не запоминается, файл, которого больше нет, пропускается
// (текущей становится ближайшая левее).
func TestTabsRestore(t *testing.T) {
	lv := newLive(t, "", 90, 14)
	lv.m.ed.stop()
	base := filepath.Join(t.TempDir(), "lagezentrum")
	lv.m = lv.m.baseClosed()
	lv.m.envBase = base
	if err := createBase(base, false); err != nil {
		t.Fatal(err)
	}
	for name, text := range map[string]string{"а.md": "первая\n", "б.md": "вторая\n", "в.md": "третья\n"} {
		os.WriteFile(filepath.Join(base, name), []byte(text), 0o600)
	}
	lv.update(baseCheckMsg{})
	lv.pump("открыта", func(m model) bool { return m.open && screenHas("первая")(m) })
	lv.typ(ctrlDigit('3'))
	lv.m = lv.m.openFile("б.md")
	lv.typ(ctrlDigit('5'))
	lv.m = lv.m.openFile("в.md")
	lv.pump("три вкладки", tabsAre("в.md", "а.md", "б.md", "в.md"))
	lv.typ(ctrlDigit('7'))
	lv.pump("пустая", tabsAre("", "а.md", "б.md", "в.md", ""))
	if msg, _ := lv.m.saveTree()().(treeSavedMsg); msg.err != nil {
		t.Fatal(msg.err)
	}

	lv.m.ed.stop()
	lv.m = lv.m.baseClosed()
	os.Remove(filepath.Join(base, "в.md"))
	lv.update(baseCheckMsg{})
	lv.pump("снова открыта", func(m model) bool { return m.open && screenHas("вторая")(m) })
	lv.pump("вкладки вернулись", tabsAre("б.md", "а.md", "б.md"))
	if !slices.Equal(lv.m.nums, []int{1, 3}) || lv.m.tab != 1 {
		t.Fatalf("номера %v, текущая %d", lv.m.nums, lv.m.tab)
	}
	lv.typ(ctrlDigit('1'))
	lv.pump("первая вкладка", func(m model) bool { return tabsAre("а.md", "а.md", "б.md")(m) && screenHas("первая")(m) })
}
