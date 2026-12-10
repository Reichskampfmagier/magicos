package main

import (
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// TestWindowFits — окно ровно заполняет стартовый размер на обеих вкладках:
// столько строк и такой ширины, сколько знаков у окна; рамка по краям,
// вкладки — в верхней линии.
func TestWindowFits(t *testing.T) {
	t.Setenv("KITTY_WINDOW_ID", "1")
	defer func(f func() (int, int)) { cellSize = f }(cellSize)
	cellSize = func() (int, int) { return 9, 18 }
	m := newModel(MiniConfig{Sockets: 2, Slots: 8, Sticks: 4, GPUs: gpuSizes(1), Drives: []string{"nvme", "hdd"}}, true)
	m.window = true
	mm, cmd := m.Update(tea.WindowSizeMsg{Width: WindowCols, Height: WindowRows})
	m = drain(mm.(model), cmd)
	for _, key := range []string{"1", "2"} {
		mm, cmd = m.Update(tea.KeyPressMsg{Code: rune(key[0]), Text: key})
		m = drain(mm.(model), cmd)
		v := m.View()
		if !v.AltScreen {
			t.Errorf("вкладка %s: окно не во весь терминал (AltScreen)", key)
		}
		lines := strings.Split(v.Content, "\n")
		if len(lines) != WindowRows {
			t.Errorf("вкладка %s: %d строк, надо %d", key, len(lines), WindowRows)
		}
		for i, l := range lines {
			if w := ansi.StringWidth(l); w != WindowCols {
				t.Errorf("вкладка %s: строка %d шириной %d, надо %d: %q", key, i, w, WindowCols, ansi.Strip(l))
			}
		}
		top := ansi.Strip(lines[0])
		if !strings.HasPrefix(top, "┌") || !strings.Contains(top, "system") || !strings.Contains(top, "hardware") {
			t.Errorf("вкладка %s: верхняя линия без вкладок: %q", key, top)
		}
		if bot := ansi.Strip(lines[len(lines)-1]); !strings.HasPrefix(bot, "└") || !strings.Contains(bot, "quit") {
			t.Errorf("вкладка %s: нижняя линия без подсказок: %q", key, bot)
		}
		if want := int(key[0] - '1'); m.tab != want {
			t.Errorf("клавиша %s: вкладка %d, надо %d", key, m.tab, want)
		}
	}
}

// TestWindowOpen — лаунчер открывает окно через superfetch --open (имя
// программы в Exec — superfetch, а не kitty: иначе любое окно kitty
// считалось бы окном superfetch), а --open — kitty с app_id окна и
// стартовым размером, в котором работает --window.
func TestWindowOpen(t *testing.T) {
	b, err := os.ReadFile("../../dist/applications/" + AppID + ".desktop")
	if err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`(?m)^Exec=superfetch --open$`).Match(b) {
		t.Errorf("%s.desktop: Exec не superfetch --open", AppID)
	}
	got := strings.Join(openArgv("/usr/bin/kitty", "/usr/bin/superfetch"), " ")
	want := "/usr/bin/kitty --class " + AppID + " -o remember_window_size=no -o initial_window_width=" +
		strconv.Itoa(WindowCols) + "c -o initial_window_height=" + strconv.Itoa(WindowRows) + "c /usr/bin/superfetch --window"
	if got != want {
		t.Errorf("openArgv:\n%s\nнадо\n%s", got, want)
	}
}

// TestWindowFitSize — окно по размеру сводки (fitSize): тело целиком
// влезает, слева от него — ровно рамка и отступ windowPad, сверху и снизу
// — сразу рамка, без пустот; миниатюра не выше сводки.
func TestWindowFitSize(t *testing.T) {
	t.Setenv("KITTY_WINDOW_ID", "1")
	defer func(f func() (int, int)) { cellSize = f }(cellSize)
	cellSize = func() (int, int) { return 9, 18 }
	m := newModel(MiniConfig{Sockets: 1, Slots: 4, Sticks: 2, GPUs: gpuSizes(1), Drives: []string{"nvme"}}, true)
	m.window = true
	mm, cmd := m.Update(tea.WindowSizeMsg{Width: WindowCols, Height: WindowRows})
	m = drain(mm.(model), cmd)
	cols, rows := m.fitSize()
	bw, bh := m.bodySize()
	mm, cmd = m.Update(tea.WindowSizeMsg{Width: cols, Height: rows})
	m = drain(mm.(model), cmd)
	if gotW, gotH := m.bodySize(); gotW != bw || gotH != bh {
		t.Errorf("по размеру окна тело стало %dx%d, было %dx%d", gotW, gotH, bw, bh)
	}
	view := func(tab int) []string {
		m.tab = tab
		lines := strings.Split(m.View().Content, "\n")
		if len(lines) != rows {
			t.Fatalf("вкладка %d: %d строк, надо %d", tab, len(lines), rows)
		}
		return lines
	}
	inner := func(l string) string { return strings.TrimSuffix(strings.TrimPrefix(ansi.Strip(l), "│"), "│") }

	// Вкладка system: серафим во всю высоту тела — первая непустая
	// строка начинается сразу после рамки и отступа.
	for _, l := range view(0)[1 : rows-1] {
		if in := inner(l); strings.TrimSpace(in) != "" {
			if lead := len(in) - len(strings.TrimLeft(in, " ")); lead != windowPad {
				t.Errorf("слева от тела %d пробелов, надо %d: %q", lead, windowPad, in)
			}
			break
		}
	}

	// Окно — по более высокой вкладке: на ней под верхней линией и над
	// нижней сразу тело, пустых строк нет.
	m.tab = 1
	tall := 0
	if len(m.bodyLines(0)) == bh {
		tall = 1
	}
	lines := view(tall)
	for _, i := range []int{1, rows - 2} {
		if strings.TrimSpace(inner(lines[i])) == "" {
			t.Errorf("вкладка %d: строка %d пустая — пустота у рамки", tall, i)
		}
	}
}
