package main

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// ev — событие redraw, как его присылает Neovim: имя и наборы аргументов.
func ev(name string, args ...[]any) []any {
	out := []any{name}
	for _, a := range args {
		out = append(out, a)
	}
	return out
}

// cells — клетки grid_line: каждая [text, hl, repeat] (хвост можно не писать).
func cells(cs ...[]any) []any {
	out := make([]any, len(cs))
	for i, c := range cs {
		out[i] = c
	}
	return out
}

func applyOK(t *testing.T, s *screen, events ...[]any) {
	t.Helper()
	if err := s.apply(events); err != nil {
		t.Fatal(err)
	}
}

func TestScreenLine(t *testing.T) {
	s := newScreen()
	// Числа приходят разными целыми типами msgpack — как настоящие.
	applyOK(t, s,
		ev("grid_resize", []any{int64(1), uint64(10), int64(3)}),
		ev("grid_line",
			[]any{1, 0, 0, cells([]any{"a", 5}, []any{"b"}, []any{"-", 7, 3}), false},
			[]any{1, 1, 2, cells([]any{"日", 0}, []any{""}, []any{"x"}), false},
		),
	)
	want := "ab---     \n  日x     \n          "
	if got := s.text(); got != want {
		t.Errorf("сетка:\n%q\nwant\n%q", got, want)
	}
	// Номер оформления переходит на клетки без своего: b — тоже 5.
	if s.cells[0][1].hl != 5 || s.cells[0][2].hl != 7 || s.cells[0][4].hl != 7 {
		t.Errorf("оформление: %+v", s.cells[0][:5])
	}
	// Клетки за краем — не паника, а пропуск.
	applyOK(t, s, ev("grid_line", []any{1, 2, 8, cells([]any{"z", 0, 5}), false}, []any{1, 9, 0, cells([]any{"q"}), false}))
	if got := s.text()[len(s.text())-2:]; got != "zz" {
		t.Errorf("конец строки %q", got)
	}
}

func TestScreenScroll(t *testing.T) {
	s := newScreen()
	applyOK(t, s, ev("grid_resize", []any{1, 3, 4}))
	for r, l := range []string{"aaa", "bbb", "ccc", "ddd"} {
		applyOK(t, s, ev("grid_line", []any{1, r, 0, cells([]any{l[:1], 0, 3}), false}))
	}
	// Вверх на одну строку в области 0…3 — d остаётся (её Neovim перерисует).
	applyOK(t, s, ev("grid_scroll", []any{1, 0, 4, 0, 3, 1, 0}))
	if got := s.text(); got != "bbb\nccc\nddd\nddd" {
		t.Errorf("вверх:\n%s", got)
	}
	// Вниз на две в области 1…3.
	applyOK(t, s, ev("grid_scroll", []any{1, 1, 4, 0, 3, -2, 0}))
	if got := s.text(); got != "bbb\nccc\nddd\nccc" {
		t.Errorf("вниз:\n%s", got)
	}
	applyOK(t, s, ev("grid_clear", []any{1}))
	if got := s.text(); got != "   \n   \n   \n   " {
		t.Errorf("очистка:\n%q", got)
	}
}

// Размер меняется — что было, остаётся; курсор не выходит за сетку.
func TestScreenResize(t *testing.T) {
	s := newScreen()
	applyOK(t, s, ev("grid_resize", []any{1, 4, 2}), ev("grid_line", []any{1, 0, 0, cells([]any{"a"}, []any{"b"}), false}),
		ev("grid_cursor_goto", []any{1, 1, 3}))
	applyOK(t, s, ev("grid_resize", []any{1, 2, 1}))
	if got := s.text(); got != "ab" {
		t.Errorf("после сужения %q", got)
	}
	if s.row != 0 || s.col != 1 {
		t.Errorf("курсор %d:%d за сеткой", s.row, s.col)
	}
}

func TestScreenModes(t *testing.T) {
	s := newScreen()
	modes := []any{
		map[string]any{"name": "normal", "short_name": "n", "cursor_shape": "block", "cell_percentage": int64(0)},
		map[string]any{"name": "insert", "short_name": "i", "cursor_shape": "vertical", "cell_percentage": int64(25)},
	}
	applyOK(t, s, ev("mode_info_set", []any{true, modes}), ev("mode_change", []any{"normal", 0}))
	if s.cursorShape() != "block" || modeWord(s.mode) != "normal" {
		t.Errorf("normal: %q %q", s.cursorShape(), s.mode)
	}
	applyOK(t, s, ev("mode_change", []any{"insert", int64(1)}))
	if s.cursorShape() != "vertical" || modeWord(s.mode) != "insert" {
		t.Errorf("insert: %q %q", s.cursorShape(), s.mode)
	}
	for mode, want := range map[string]string{"visual": "visual", "visual_select": "select", "cmdline_normal": "command",
		"replace": "replace", "operator": "normal", "": "—"} {
		if got := modeWord(mode); got != want {
			t.Errorf("modeWord(%q) = %q, want %q", mode, got, want)
		}
	}
}

func TestScreenAttrs(t *testing.T) {
	s := newScreen()
	applyOK(t, s,
		ev("default_colors_set", []any{int64(0xaaaaaa), int64(-1), int64(-1), 0, 0}),
		ev("hl_attr_define", []any{3, map[string]any{"foreground": uint64(0x112233), "bold": true, "italic": true}, map[string]any{}, []any{}}),
	)
	a := s.attrs[3]
	if a.fg != 0x112233 || a.bg != noColor || !a.bold || !a.italic || a.underline {
		t.Errorf("оформление %+v", a)
	}
	if s.fg != 0xaaaaaa || s.bg != noColor {
		t.Errorf("обычные цвета %x %x", s.fg, s.bg)
	}
}

// Строка экрана — ровно нужной ширины, широкие знаки не сдвигают её.
func TestRenderRow(t *testing.T) {
	s := newScreen()
	applyOK(t, s, ev("grid_resize", []any{1, 8, 1}),
		ev("hl_attr_define", []any{2, map[string]any{"foreground": 0xff0000, "bold": true}, map[string]any{}, []any{}}),
		ev("grid_line", []any{1, 0, 0, cells([]any{"a", 2}, []any{"日", 0}, []any{""}, []any{"😀"}, []any{""}, []any{"b"}, []any{"c"}, []any{"日"}), false}))
	for _, w := range []int{8, 7, 10, 3, 2} {
		r := s.rows(w, 2)
		for i, row := range r {
			if got := lipgloss.Width(row); got != w {
				t.Errorf("ширина %d, строка %d: %d %q", w, i, got, ansi.Strip(row))
			}
		}
	}
	// Широкий знак у самого края не влезает — пробел.
	if got := ansi.Strip(s.rows(8, 1)[0]); got != "a日😀bc " {
		t.Errorf("строка %q", got)
	}
	if got := ansi.Strip(s.rows(2, 1)[0]); got != "a " {
		t.Errorf("узкая строка %q", got)
	}
	// Оформление: красный жирный — только у a.
	if row := s.rows(8, 1)[0]; !strings.HasPrefix(row, "\x1b[38;2;255;0;0;1ma") && !strings.HasPrefix(row, "\x1b[1;38;2;255;0;0ma") {
		t.Errorf("нет оформления у a: %q", row)
	}
}

// Правая половина широкого знака без левой (Neovim перерисовал часть
// строки) — пробел, ширина та же.
func TestRenderOrphan(t *testing.T) {
	s := newScreen()
	applyOK(t, s, ev("grid_resize", []any{1, 4, 1}), ev("grid_line", []any{1, 0, 0, cells([]any{""}, []any{"a"}, []any{"b"}, []any{"c"}), false}))
	if got := ansi.Strip(s.rows(4, 1)[0]); got != " abc" {
		t.Errorf("строка %q", got)
	}
}

func TestNvimKey(t *testing.T) {
	for _, c := range []struct {
		k    tea.Key
		want string
	}{
		{tea.Key{Code: 'a', Text: "a"}, "a"},
		{tea.Key{Code: 'a', Text: "A", Mod: tea.ModShift, ShiftedCode: 'A'}, "A"},
		{tea.Key{Code: 'ф', Text: "ф", BaseCode: 'a'}, "ф"},
		{tea.Key{Code: '<', Text: "<"}, "<lt>"},
		{tea.Key{Code: ' ', Text: " "}, " "},
		{tea.Key{Code: tea.KeyEnter}, "<CR>"},
		{tea.Key{Code: tea.KeyEnter, Text: "\r"}, "<CR>"},
		{tea.Key{Code: tea.KeyTab, Text: "\t"}, "<Tab>"},
		{tea.Key{Code: tea.KeyEscape}, "<Esc>"},
		{tea.Key{Code: tea.KeyBackspace}, "<BS>"},
		{tea.Key{Code: tea.KeyBackspace, Mod: tea.ModCtrl}, "<C-BS>"},
		{tea.Key{Code: tea.KeyUp}, "<Up>"},
		{tea.Key{Code: tea.KeyLeft, Mod: tea.ModShift | tea.ModAlt}, "<S-M-Left>"},
		{tea.Key{Code: tea.KeyF5}, "<F5>"},
		{tea.Key{Code: 'w', Mod: tea.ModCtrl}, "<C-w>"},
		{tea.Key{Code: 'ц', BaseCode: 'w', Mod: tea.ModCtrl}, "<C-w>"}, // русская раскладка
		{tea.Key{Code: 'a', Mod: tea.ModAlt}, "<M-a>"},
		{tea.Key{Code: 'a', Mod: tea.ModAlt | tea.ModShift}, "<M-A>"},
		{tea.Key{Code: 'a', Mod: tea.ModCtrl | tea.ModShift}, "<C-S-A>"},
		{tea.Key{Code: '1', ShiftedCode: '!', Mod: tea.ModAlt | tea.ModShift}, "<M-!>"},
		{tea.Key{Code: '<', Mod: tea.ModCtrl}, "<C-lt>"},
		{tea.Key{Code: tea.KeyLeftShift, Mod: tea.ModShift}, ""},
	} {
		if got := nvimKey(c.k); got != c.want {
			t.Errorf("%v: %q, want %q", c.k, got, c.want)
		}
	}
}

// Командные режимы — по клавише стандартной раскладки; аргумент f, t, r —
// как набран; вставка и командная строка — как набраны.
func TestKeysLayout(t *testing.T) {
	ru := func(typed, base rune) tea.KeyPressMsg {
		return tea.KeyPressMsg{Code: typed, Text: string(typed), BaseCode: base}
	}
	shift := func(k tea.KeyPressMsg, upper rune) tea.KeyPressMsg {
		k.Mod, k.Text = tea.ModShift, string(upper)
		return k
	}
	m := sized(settings{}, 80, 20)
	m.scr = newScreen()
	m.scr.mode = "normal"
	for _, c := range []struct {
		k    tea.KeyPressMsg
		want string
	}{
		{ru('о', 'j'), "j"},
		{shift(ru('ш', 'i'), 'Ш'), "I"},
		{shift(ru('ж', ';'), 'Ж'), ":"},
		{ru('.', '/'), "/"},                          // «.» на клавише / — поиск
		{shift(ru('7', '7'), '?'), "&"},              // Shift+7: на русской «?», команда — &
		{tea.KeyPressMsg{Code: 'ш', Text: "ш"}, "i"}, // без протокола kitty — по таблице
		{tea.KeyPressMsg{Code: 'j', Text: "j"}, "j"},
		{tea.KeyPressMsg{Code: 'ч', BaseCode: 'x', Mod: tea.ModCtrl}, "<C-x>"},
	} {
		m.scr.mode = "normal" // «:» и «/» переключают его в командную строку
		if got, _ := m.keysFor(c.k); got != c.want {
			t.Errorf("normal %q: %q, want %q", c.k.Text, got, c.want)
		}
	}
	m.scr.mode = "normal"
	// f — аргумент как набран, после него — снова команды.
	keys, arg := m.keysFor(ru('а', 'f'))
	if keys != "f" || !arg {
		t.Fatalf("f: %q %v", keys, arg)
	}
	m.argNext = true
	if got, arg := m.keysFor(ru('в', 'd')); got != "в" || arg {
		t.Errorf("аргумент f: %q %v", got, arg)
	}
	m.argNext = false
	// "a — регистр латинский: переводится.
	if got, _ := m.keysFor(ru('ф', 'a')); got != "a" {
		t.Errorf("регистр: %q", got)
	}
	for _, mode := range []string{"insert", "cmdline_normal", "replace", "visual_select"} {
		m.scr.mode = mode
		if got, _ := m.keysFor(ru('о', 'j')); got != "о" {
			t.Errorf("%s: %q, want «о»", mode, got)
		}
	}
	m.scr.mode = "visual"
	if got, _ := m.keysFor(ru('о', 'j')); got != "j" {
		t.Errorf("visual: %q", got)
	}
}
