package main

import (
	"fmt"
	"strings"
)

// Модель экрана Neovim. Neovim работает невидимо (--embed) и присылает
// события протокола интерфейса (:help ui, ext_linegrid): какие клетки
// перерисовать, где курсор, какой режим. Модель собирает из них сетку
// клеток; рисует её Lagezentrum (render.go), и только по событию flush —
// так на экран никогда не попадает полкадра.
//
// Сетка одна (ext_multigrid выключен), её номер всегда 1.

// cell — клетка сетки. text — знак (или несколько: буква с ударением);
// "" — правая половина широкого знака слева (日, эмодзи).
type cell struct {
	text string
	hl   int // номер оформления (hl_attr_define); 0 — обычное
}

// hlAttr — оформление клеток (hl_attr_define, цвета rgb). Цвет -1 — не
// задан: берётся обычный (default_colors_set).
type hlAttr struct {
	fg, bg, sp                        int
	bold, italic, strike, reverse     bool
	underline, undercurl, underdouble bool
	underdotted, underdashed          bool
}

// noColor — цвет не задан.
const noColor = -1

func plainAttr() hlAttr { return hlAttr{fg: noColor, bg: noColor, sp: noColor} }

// modeInfo — вид курсора в режиме (mode_info_set).
type modeInfo struct {
	name, short string
	shape       string // block, horizontal, vertical
	percent     int    // какую долю клетки занимает черта
}

// screen — что сейчас на экране Neovim.
type screen struct {
	w, h       int
	cells      [][]cell
	attrs      map[int]hlAttr
	fg, bg, sp int // обычные цвета (default_colors_set); -1 — цвета терминала

	row, col int // курсор
	busy     bool

	cursorStyled bool       // Neovim задаёт вид курсора (mode_info_set)
	modes        []modeInfo // виды курсора по номеру режима
	mode         string     // режим (mode_change): normal, insert, visual…
	modeIdx      int
	selecting    bool // выделение — select, а не visual (nvimSelectMsg)

	cmd          []cmdline // командная строка по уровням; пусто — закрыта (cmdline.go)
	pum          *popup    // меню дополнения; nil — нет
	msgs         []message // сообщения на экране
	history      []message // :messages
	historyShown bool
}

func newScreen() *screen {
	return &screen{attrs: map[int]hlAttr{}, fg: noColor, bg: noColor, sp: noColor}
}

// apply — применить пачку событий redraw: каждое — имя и наборы
// аргументов (одно событие может прийти сразу для нескольких строк).
// Неизвестные события пропускаются: протокол растёт.
func (s *screen) apply(events [][]any) error {
	for _, ev := range events {
		if len(ev) == 0 {
			continue
		}
		name, _ := ev[0].(string)
		for _, a := range ev[1:] {
			args, _ := a.([]any)
			if err := s.event(name, args); err != nil {
				return fmt.Errorf("%s: %w", name, err)
			}
		}
	}
	return nil
}

// event — одно событие с аргументами args.
func (s *screen) event(name string, args []any) error {
	if ok, err := s.cmdEvent(name, args); ok {
		return err
	}
	switch name {
	case "grid_resize": // grid, width, height
		if len(args) < 3 {
			return errArgs
		}
		s.resize(toInt(args[1]), toInt(args[2]))
	case "grid_clear":
		s.clear()
	case "grid_line": // grid, row, col_start, cells, wrap
		if len(args) < 4 {
			return errArgs
		}
		cells, _ := args[3].([]any)
		s.line(toInt(args[1]), toInt(args[2]), cells)
	case "grid_scroll": // grid, top, bot, left, right, rows, cols
		if len(args) < 6 {
			return errArgs
		}
		s.scroll(toInt(args[1]), toInt(args[2]), toInt(args[3]), toInt(args[4]), toInt(args[5]))
	case "grid_cursor_goto": // grid, row, col
		if len(args) < 3 {
			return errArgs
		}
		s.row, s.col = toInt(args[1]), toInt(args[2])
	case "hl_attr_define": // id, rgb_attr, cterm_attr, info
		if len(args) < 2 {
			return errArgs
		}
		m, _ := args[1].(map[string]any)
		s.attrs[toInt(args[0])] = parseAttr(m)
	case "default_colors_set": // rgb_fg, rgb_bg, rgb_sp, cterm_fg, cterm_bg
		if len(args) < 3 {
			return errArgs
		}
		s.fg, s.bg, s.sp = toInt(args[0]), toInt(args[1]), toInt(args[2])
	case "mode_info_set": // cursor_style_enabled, mode_info
		if len(args) < 2 {
			return errArgs
		}
		s.cursorStyled, _ = args[0].(bool)
		list, _ := args[1].([]any)
		s.modes = s.modes[:0]
		for _, it := range list {
			m, _ := it.(map[string]any)
			s.modes = append(s.modes, modeInfo{
				name:    toStr(m["name"]),
				short:   toStr(m["short_name"]),
				shape:   toStr(m["cursor_shape"]),
				percent: toInt(m["cell_percentage"]),
			})
		}
	case "mode_change": // mode, mode_idx
		if len(args) < 2 {
			return errArgs
		}
		s.mode, s.modeIdx = toStr(args[0]), toInt(args[1])
		if !strings.HasPrefix(s.mode, "visual") {
			s.selecting = false
		}
	case "busy_start":
		s.busy = true
	case "busy_stop":
		s.busy = false
	}
	return nil
}

var errArgs = fmt.Errorf("too few arguments")

// resize — новый размер сетки; что было — остаётся на месте.
func (s *screen) resize(w, h int) {
	w, h = max(w, 0), max(h, 0)
	cells := make([][]cell, h)
	for r := range cells {
		cells[r] = blankRow(w)
		if r < len(s.cells) {
			copy(cells[r], s.cells[r])
		}
	}
	s.w, s.h, s.cells = w, h, cells
	s.row, s.col = min(s.row, max(h-1, 0)), min(s.col, max(w-1, 0))
}

func blankRow(w int) []cell {
	r := make([]cell, w)
	for i := range r {
		r[i] = cell{text: " "}
	}
	return r
}

// clear — все клетки пустые.
func (s *screen) clear() {
	for r := range s.cells {
		s.cells[r] = blankRow(s.w)
	}
}

// line — клетки строки row с col: каждая — [text, hl_id, repeat].
// Номер оформления, если не указан, — как у клетки перед ней; repeat —
// сколько раз повторить.
func (s *screen) line(row, col int, cells []any) {
	if row < 0 || row >= s.h {
		return
	}
	line, hl := s.cells[row], 0
	for _, c := range cells {
		parts, _ := c.([]any)
		if len(parts) == 0 {
			continue
		}
		text := toStr(parts[0])
		if len(parts) > 1 {
			hl = toInt(parts[1])
		}
		n := 1
		if len(parts) > 2 {
			n = toInt(parts[2])
		}
		for range n {
			if col >= 0 && col < len(line) {
				line[col] = cell{text: text, hl: hl}
			}
			col++
		}
	}
}

// scroll — строки области top…bot-1, столбцы left…right-1 сдвигаются
// вверх на rows (вниз, если rows < 0). Освободившиеся строки Neovim
// перерисует сам следующими событиями.
func (s *screen) scroll(top, bot, left, right, rows int) {
	top, bot = max(top, 0), min(bot, s.h)
	left, right = max(left, 0), min(right, s.w)
	if left >= right {
		return
	}
	if rows > 0 {
		for r := top; r+rows < bot; r++ {
			copy(s.cells[r][left:right], s.cells[r+rows][left:right])
		}
	} else if rows < 0 {
		for r := bot - 1; r+rows >= top; r-- {
			copy(s.cells[r][left:right], s.cells[r+rows][left:right])
		}
	}
}

// cursorShape — вид курсора в текущем режиме: block, horizontal или
// vertical; "" — Neovim вид не задаёт.
// guessMode — режим, о котором Neovim ещё не сообщил, но который точно
// будет (Ctrl+I, «:»): слово и форма курсора — сразу.
func (s *screen) guessMode(name string) {
	s.mode, s.selecting = name, false
	for i, mi := range s.modes {
		if mi.name == name {
			s.modeIdx = i
		}
	}
}

func (s *screen) cursorShape() string {
	if !s.cursorStyled || s.modeIdx < 0 || s.modeIdx >= len(s.modes) {
		return ""
	}
	return s.modes[s.modeIdx].shape
}

// text — сетка обычным текстом, строка на строку (для тестов и отладки).
func (s *screen) text() string {
	var b strings.Builder
	for r, line := range s.cells {
		if r > 0 {
			b.WriteByte('\n')
		}
		for _, c := range line {
			b.WriteString(c.text)
		}
	}
	return b.String()
}

// parseAttr — оформление из rgb_attr события hl_attr_define.
func parseAttr(m map[string]any) hlAttr {
	a := plainAttr()
	color := func(k string) int {
		if v, ok := m[k]; ok {
			return toInt(v)
		}
		return noColor
	}
	flag := func(k string) bool { b, _ := m[k].(bool); return b }
	a.fg, a.bg, a.sp = color("foreground"), color("background"), color("special")
	a.bold, a.italic, a.strike, a.reverse = flag("bold"), flag("italic"), flag("strikethrough"), flag("reverse")
	a.underline, a.undercurl, a.underdouble = flag("underline"), flag("undercurl"), flag("underdouble")
	a.underdotted, a.underdashed = flag("underdotted"), flag("underdashed")
	return a
}

// toInt — число из msgpack: оно приходит как int64, uint64 или другим
// целым — смотря по величине.
func toInt(v any) int {
	switch n := v.(type) {
	case int:
		return n
	case int8:
		return int(n)
	case int16:
		return int(n)
	case int32:
		return int(n)
	case int64:
		return int(n)
	case uint8:
		return int(n)
	case uint16:
		return int(n)
	case uint32:
		return int(n)
	case uint64:
		return int(n)
	case float64:
		return int(n)
	}
	return 0
}

func toStr(v any) string {
	switch s := v.(type) {
	case string:
		return s
	case []byte:
		return string(s)
	}
	return ""
}
