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

// Дом показывается как ~/ (сам дом — «~/», вложенная папка — «~/work»).
func TestViewTilde(t *testing.T) {
	home := t.TempDir()
	work := filepath.Join(home, "work")
	if err := os.Mkdir(work, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	m := newModel(theme.New(true), work, filepath.Join(t.TempDir(), "out"))
	if !strings.Contains(viewAt(t, m, 80, 18), "~/work") {
		t.Fatalf("view without ~/work:\n%s", viewAt(t, m, 80, 18))
	}
	m = newModel(theme.New(true), home, filepath.Join(t.TempDir(), "out"))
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
	m := newModel(theme.New(true), dir, filepath.Join(t.TempDir(), "out"))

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
	m := newModel(theme.New(true), t.TempDir(), filepath.Join(t.TempDir(), "out"))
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
	m := newModel(theme.New(true), sub, filepath.Join(t.TempDir(), "out"))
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
