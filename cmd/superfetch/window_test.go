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

// TestWindowFits — окно ровно заполняет размер службы на обеих вкладках:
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

// TestWindowUnitSize — размер окна в службе — тот, под который рисуется
// окно.
func TestWindowUnitSize(t *testing.T) {
	b, err := os.ReadFile("../../dist/systemd/user/" + WindowUnit)
	if err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]int{"initial_window_width": WindowCols, "initial_window_height": WindowRows} {
		m := regexp.MustCompile(key + `=(\d+)c`).FindSubmatch(b)
		if m == nil || string(m[1]) != strconv.Itoa(want) {
			t.Errorf("%s в %s: %q, надо %d", key, WindowUnit, m, want)
		}
	}
	if !strings.Contains(string(b), "--class "+AppID) || !strings.Contains(string(b), "/usr/bin/superfetch --window") {
		t.Errorf("%s: окно не %s или не superfetch --window", WindowUnit, AppID)
	}
}
