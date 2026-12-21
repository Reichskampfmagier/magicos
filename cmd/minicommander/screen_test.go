package main

import (
	"fmt"
	"image/color"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"magicos/internal/theme"
)

// Управляющие знаки и битый UTF-8 — «?»; обычный текст (и кириллица) — как есть.
func TestSafe(t *testing.T) {
	for in, want := range map[string]string{
		"обычное имя.txt":  "обычное имя.txt",
		"a\nb":             "a?b",
		"x\ry":             "x?y",
		"\x1b]8;;evil\x07": "?]8;;evil?",
		"del\x7f":          "del?",
		"c1\u009b":         "c1?",
		"bad\xff":          "bad?",
	} {
		if got := safe(in); got != want {
			t.Errorf("safe(%q) = %q, want %q", in, got, want)
		}
	}
}

// Имя с переводом строки и ESC: в кадре одна строка на файл, ESC нет.
func TestViewControlName(t *testing.T) {
	dir := t.TempDir()
	name := "evil\n\x1b[31mred"
	if err := os.WriteFile(filepath.Join(dir, name), nil, 0o644); err != nil {
		t.Skip("имя не создаётся:", err)
	}
	m := at(t, dir, false)
	content := ansi.Strip(viewAt(t, m, 80, 18))
	if !strings.Contains(content, "evil??[31mred") {
		t.Fatalf("имени нет или не очищено:\n%q", content)
	}
}

// Поле переименования длиннее окна: каретка видна, строка не шире окна.
func TestFitField(t *testing.T) {
	long := strings.Repeat("a", 100)
	for _, c := range []struct{ before, after string }{
		{long, ""}, {"", long}, {long, long}, {"ab", "cd"},
	} {
		b, a := fitField(c.before, c.after, 20)
		if w := ansi.StringWidth(b + a); w > 20 {
			t.Errorf("%d+%d: ширина %d", len(c.before), len(c.after), w)
		}
		if c.before == "ab" && (b != "ab" || a != "cd") {
			t.Errorf("короткое изменено: %q %q", b, a)
		}
	}
}

// Вставка текста (PasteMsg) — в поиск и в имя; переводы строк выпадают.
func TestPasteText(t *testing.T) {
	m, _ := fixture(t)
	m = press(m, ctrl('f'))
	mm, _ := m.Update(tea.PasteMsg{Content: "zeb\n"})
	m = mm.(model)
	if string(m.filterText) != "zeb" || len(m.view) != 1 {
		t.Fatalf("поиск %q, строк %d", string(m.filterText), len(m.view))
	}
	m, _ = fixture(t)
	m = press(m, keyPress(tea.KeyDown), keyPress('n'), keyPress(tea.KeyLeft))
	mm, _ = m.Update(tea.PasteMsg{Content: "new-"})
	m = mm.(model)
	if string(m.renameText) != "Zebra.tx"+"new-"+"t" { // на месте каретки
		t.Fatalf("имя %q", string(m.renameText))
	}
	if got, _ := insertText(nil, 0, strings.Repeat("x", 1000)); len(got) != fieldLimit {
		t.Fatalf("длина %d", len(got))
	}
}

// Сетка подсказок без отпускания h: любая другая клавиша или клик её снимает.
func TestHelpStuck(t *testing.T) {
	m, _ := fixture(t)
	m.releases = true // терминал обещал отпускание, но не прислал
	m = press(m, keyPress('h'))
	if !m.help {
		t.Fatal("help не включился")
	}
	m = press(m, keyPress(tea.KeyDown))
	if m.help {
		t.Fatal("help не снят клавишей")
	}
	m = press(m, keyPress('h'))
	mm, _ := m.Update(tea.MouseClickMsg{Button: tea.MouseLeft, X: 3, Y: 2})
	if mm.(model).help {
		t.Fatal("help не снят кликом")
	}
}

// Дата из будущего — днём, а не «-525600 m ago».
func TestFutureDate(t *testing.T) {
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.Local)
	if got := fmtDate(now.AddDate(1, 0, 0), now); got != "20.12.2027" {
		t.Fatalf("got %q", got)
	}
}

// Колонка created — дата создания, не изменения; нет её — «—».
func TestCreatedColumn(t *testing.T) {
	m, _ := fixture(t)
	old := time.Now().AddDate(-1, 0, 0)
	for i := range m.view {
		m.view[i].mtime, m.view[i].btime = old, time.Time{}
	}
	m.cols.created = true
	content := ansi.Strip(viewAt(t, m, 80, 18))
	if strings.Contains(content, old.Format("02.01.2006")) || !strings.Contains(content, "—") {
		t.Fatalf("created показывает mtime:\n%s", content)
	}
}

// $EDITOR с аргументами: «code --wait» → code, --wait, файл.
func TestEditorArgs(t *testing.T) {
	orig := editorFn
	t.Cleanup(func() { editorFn = orig })
	var got []string
	editorFn = func(name string, args ...string) error {
		got = append([]string{name}, args...)
		return nil
	}
	t.Setenv("EDITOR", "code --wait")
	m, _ := fixture(t)
	m = press(m, keyPress(tea.KeyDown), keyPress('f'))
	if len(got) != 3 || got[0] != "code" || got[1] != "--wait" || filepath.Base(got[2]) != "Zebra.txt" {
		t.Fatalf("запуск %q", got)
	}
}

// Файл результата не пишется — окно не закрывается, причина видна.
func TestFinishWriteError(t *testing.T) {
	m, _ := fixture(t)
	m.outPath = filepath.Join(t.TempDir(), "no", "such", "out")
	m = press(m, keyPress(tea.KeyEnter))
	if m.quit || !strings.Contains(m.err, "can't pass folder") {
		t.Fatalf("quit %v err %q", m.quit, m.err)
	}
}

// Узкий терминал: верхняя строка не шире окна, позиция видна.
func TestNarrowTop(t *testing.T) {
	m, _ := fixture(t)
	m.sortKey = "mtime"
	line := ansi.Strip(m.topLine(m.st, 24))
	if w := ansi.StringWidth(line); w > 24 || !strings.Contains(line, "/3") {
		t.Fatalf("ширина %d: %q", w, line)
	}
}

// bgCode — как фон цвета c выглядит в кадре.
func bgCode(c color.Color) string {
	r, g, b, _ := c.RGBA()
	return fmt.Sprintf("48;2;%d;%d;%d", r>>8, g>>8, b>>8)
}

// Скопированное — зелёный фон строки, вырезанное — красный; после
// вставки вырезанного в другую папку фон уходит.
func TestBufferRowBg(t *testing.T) {
	m, _ := fixture(t)
	fakeClip(t)
	green, red := bgCode(m.st.MarkBg[theme.Active]), bgCode(m.st.MarkBg[theme.Seen])
	m = press(m, keyPress(tea.KeyDown), keyPress(' '), ctrl('c'), keyPress(tea.KeyDown)) // Zebra.txt, курсор ушёл
	if v := viewAt(t, m, 80, 18); !strings.Contains(v, green) || strings.Contains(v, red) {
		t.Fatalf("копия без зелёного фона:\n%q", v)
	}
	m = press(m, keyPress(tea.KeyUp), ctrl('x'), keyPress(tea.KeyDown))
	if v := viewAt(t, m, 80, 18); !strings.Contains(v, red) || strings.Contains(v, green) {
		t.Fatalf("вырезанное без красного фона:\n%q", v)
	}
	m = press(m, keyPress(tea.KeyUp), keyPress(tea.KeyUp), keyPress(tea.KeyRight), ctrl('v')) // в sub
	m = press(m, keyPress(tea.KeyLeft))
	if v := viewAt(t, m, 80, 18); strings.Contains(v, red) || strings.Contains(v, green) {
		t.Fatalf("фон остался после вставки:\n%q", v)
	}
}
