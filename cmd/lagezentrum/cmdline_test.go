package main

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// ch — куски [attr, text, hl] как в событиях.
func ch(texts ...string) []any {
	out := make([]any, len(texts))
	for i, t := range texts {
		out[i] = []any{0, t, 0}
	}
	return out
}

func TestCmdlineLevels(t *testing.T) {
	s := newScreen()
	applyOK(t, s, ev("cmdline_show", []any{ch("ed", "it"), 4, ":", "", 0, 1, -1}))
	c, ok := s.cmdActive()
	if txt, pos := c.text(); !ok || txt != "edit" || pos != 4 || c.firstc != ":" {
		t.Fatalf("строка %+v %q %d", c, txt, pos)
	}
	// Ctrl+R = — вложенная строка и заглушка «"» в месте курсора.
	applyOK(t, s, ev("cmdline_show", []any{ch(""), 0, "=", "", 0, 2, -1}),
		ev("cmdline_special_char", []any{"\"", true, 2}))
	if c, _ := s.cmdActive(); c.firstc != "=" {
		t.Errorf("видна не вложенная строка: %+v", c)
	}
	if txt, _ := s.cmd[1].text(); txt != "\"" {
		t.Errorf("заглушка %q", txt)
	}
	applyOK(t, s, ev("cmdline_hide", []any{2, true}))
	if c, _ := s.cmdActive(); c.firstc != ":" {
		t.Errorf("после закрытия вложенной: %+v", c)
	}
	applyOK(t, s, ev("cmdline_pos", []any{2, 1}))
	if _, pos := s.cmd[0].text(); pos != 2 {
		t.Errorf("курсор %d", pos)
	}
	applyOK(t, s, ev("cmdline_hide", []any{1, false}))
	if _, ok := s.cmdActive(); ok {
		t.Error("строка не закрылась")
	}
}

func TestPopupEvents(t *testing.T) {
	s := newScreen()
	items := []any{[]any{"alpha", "", "", ""}, []any{"alphabet", "v", "[Buf]", ""}}
	applyOK(t, s, ev("popupmenu_show", []any{items, 0, 3, 2, 1}))
	if s.pum == nil || len(s.pum.items) != 2 || s.pum.row != 3 || s.pum.col != 2 || s.pum.cmdline {
		t.Fatalf("меню %+v", s.pum)
	}
	applyOK(t, s, ev("popupmenu_select", []any{1}))
	if s.pum.sel != 1 {
		t.Error("выбор")
	}
	applyOK(t, s, ev("popupmenu_show", []any{items, -1, 0, 0, -1}))
	if !s.pum.cmdline {
		t.Error("меню командной строки")
	}
	applyOK(t, s, ev("popupmenu_hide", []any{}))
	if s.pum != nil {
		t.Error("меню не закрылось")
	}
}

func TestMessages(t *testing.T) {
	s := newScreen()
	msg := func(kind string, text string, replace, appendTo bool, id any) []any {
		return ev("msg_show", []any{kind, ch(text), replace, false, appendTo, id, ""})
	}
	applyOK(t, s, msg("search_cmd", "/zzz", false, false, int64(7)))
	applyOK(t, s, msg("emsg", "E486: Pattern not found", true, false, int64(8))) // replace_last
	if len(s.msgs) != 1 || !s.msgs[0].isError() || s.msgs[0].text() != "E486: Pattern not found" {
		t.Fatalf("замена последнего: %+v", s.msgs)
	}
	// Тот же id — замена на месте (запись файла: сначала имя, потом итог).
	s.clearMessages()
	applyOK(t, s, msg("bufwrite", `"t.md"`, false, false, "nvim.bufwrite"),
		msg("echo", "other", false, false, int64(3)),
		msg("bufwrite", `"t.md" 3L written`, false, false, "nvim.bufwrite"))
	if len(s.msgs) != 2 || s.msgs[0].text() != `"t.md" 3L written` {
		t.Errorf("замена по id: %+v", s.msgs)
	}
	applyOK(t, s, msg("echo", " more", false, true, int64(4))) // append
	if s.msgs[1].text() != "other more" {
		t.Errorf("продолжение: %q", s.msgs[1].text())
	}
	applyOK(t, s, msg("completion", "match 1 of 3", false, false, int64(5)))
	if len(s.msgs) != 2 {
		t.Error("«match 1 of 3» показано")
	}
	applyOK(t, s, ev("msg_show", []any{"empty", []any{}, false, false, false, int64(-1), ""}))
	if len(s.msgs) != 0 {
		t.Error("пустое :echo не очистило")
	}
	applyOK(t, s, ev("msg_history_show", []any{[]any{[]any{"emsg", ch("E1"), false}, []any{"echo", ch("hi"), false}}, false}))
	if !s.historyShown || len(s.history) != 2 {
		t.Errorf("история %+v", s.history)
	}
}

// Командная строка — в нижней линии ровно нужной ширины, курсор виден и
// у длинной команды.
func TestCmdLineView(t *testing.T) {
	s := newScreen()
	st := sized(settings{}, 80, 20).st
	for _, c := range []struct {
		text string
		pos  int
		w    int
	}{{"edit", 4, 40}, {strings.Repeat("x", 100), 100, 40}, {strings.Repeat("я", 50), 20, 30}} {
		cl := cmdline{content: []chunk{{0, c.text}}, pos: c.pos, firstc: ":"}
		line, x := s.cmdLine(st, cl, c.w)
		if lipgloss.Width(line) != c.w {
			t.Errorf("%q: ширина %d", c.text, lipgloss.Width(line))
		}
		if x <= 2 || x >= c.w-1 {
			t.Errorf("%q: курсор в %d из %d", c.text, x, c.w)
		}
	}
	line, _ := s.cmdLine(st, cmdline{content: []chunk{{0, "edit"}}, pos: 4, firstc: ":"}, 30)
	if got := ansi.Strip(line); !strings.HasPrefix(got, "─ :edit ─") {
		t.Errorf("строка %q", got)
	}
}

// Окно с событиями экрана events: кадр — обычным текстом.
func frameWith(t *testing.T, w, h int, events ...[]any) (model, string) {
	t.Helper()
	m := sized(settings{}, w, h)
	m.file = "n.md"
	l := m.layout()
	mm, _ := m.Update(redrawMsg{append([][]any{ev("grid_resize", []any{1, l.textW, l.h})}, append(events, ev("flush", []any{}))...)})
	m = mm.(model)
	return m, ansi.Strip(m.render())
}

func TestMessageViews(t *testing.T) {
	// Короткая ошибка — в нижней линии, с глифом.
	_, f := frameWith(t, 100, 14, ev("msg_show", []any{"emsg", ch("E492: Not an editor command"), false, true, false, 1, ""}))
	last := strings.Split(f, "\n")[12]
	if !strings.Contains(last, "! E492: Not an editor command") {
		t.Errorf("ошибки нет в нижней линии:\n%s", f)
	}
	// Многострочное — окошком в редакторе.
	_, f = frameWith(t, 100, 14, ev("msg_show", []any{"echo", ch("one\ntwo\nthree"), false, false, false, 2, ""}))
	if !strings.Contains(f, "│ three") || strings.Contains(strings.Split(f, "\n")[12], "three") {
		t.Errorf("нет окошка сообщения:\n%s", f)
	}
	// Меню дополнения командной строки — над нижней линией; строка — в ней.
	items := []any{[]any{"echo", "", "", ""}, []any{"echoerr", "", "", ""}}
	m, f := frameWith(t, 100, 14, ev("cmdline_show", []any{ch("ec"), 2, ":", "", 0, 1, -1}),
		ev("popupmenu_show", []any{items, 1, 0, 1, -1}))
	lines := strings.Split(f, "\n")
	if !strings.Contains(lines[12], ":ec") {
		t.Errorf("командной строки нет в нижней линии:\n%s", f)
	}
	if !strings.Contains(lines[11], "└") || !strings.Contains(f, "echoerr") {
		t.Errorf("меню не над нижней линией:\n%s", f)
	}
	for i, s := range strings.Split(m.render(), "\n") {
		if w := lipgloss.Width(s); i < 13 && w != 100 {
			t.Errorf("строка %d шириной %d", i, w)
		}
	}
	if c := m.cursor(); c == nil || c.Y != m.layout().h+1 {
		t.Errorf("курсор не в командной строке: %+v", c)
	}
}

// Клавиша в Neovim убирает прежние сообщения.
func TestKeyClearsMessages(t *testing.T) {
	m, _ := frameWith(t, 100, 14, ev("msg_show", []any{"echo", ch("hi"), false, false, false, 1, ""}))
	m.ed, m.file = newEditor(), "n.md"
	mm, _ := m.Update(tea.KeyPressMsg{Code: 'j', Text: "j"})
	if len(mm.(model).scr.msgs) != 0 {
		t.Error("сообщение осталось после клавиши")
	}
}
