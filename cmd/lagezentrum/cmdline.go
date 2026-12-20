package main

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

// Командная строка, меню дополнения и сообщения Neovim (ext_cmdline,
// ext_popupmenu, ext_messages): Neovim их не рисует, а присылает
// событиями; рисует Lagezentrum в стиле MagicOS (cmdview.go).
//
// Сообщения Neovim сам не убирает (msg_clear почти не приходит):
// сообщение висит до следующей клавиши, ушедшей в Neovim (clearMessages).

// chunk — кусок текста с номером оформления (hl_attr_define).
type chunk struct {
	attr int
	text string
}

// message — сообщение (msg_show).
type message struct {
	kind   string // emsg, echo, bufwrite, confirm…
	chunks []chunk
	id     string // одинаковый id — новое сообщение заменяет прежнее
}

// text — текст сообщения целиком.
func (m message) text() string { return chunksText(m.chunks) }

// isError — сообщение об ошибке: коралловым и с глифом.
func (m message) isError() bool {
	switch m.kind {
	case "emsg", "echoerr", "lua_error", "rpc_error":
		return true
	}
	return false
}

// cmdline — командная строка одного уровня (Ctrl+R = открывает вложенную).
type cmdline struct {
	content []chunk
	pos     int    // курсор: байт в тексте content
	firstc  string // «:», «/», «?», «=»; "" — у input()
	prompt  string // подсказка input() и confirm()
	indent  int
	special string // знак-заглушка в месте курсора (Ctrl+V, Ctrl+R) до следующего знака
	shift   bool   // заглушка вставлена, а не поверх
}

// text — текст строки и курсор (байт) с учётом заглушки.
func (c cmdline) text() (string, int) {
	t, pos := chunksText(c.content), min(max(c.pos, 0), len(chunksText(c.content)))
	if c.special == "" {
		return t, pos
	}
	rest := t[pos:]
	if !c.shift && rest != "" {
		_, n := utf8.DecodeRuneInString(rest)
		rest = rest[n:]
	}
	return t[:pos] + c.special + rest, pos
}

// popupItem — пункт меню дополнения.
type popupItem struct{ word, kind, menu string }

// popup — меню дополнения (popupmenu_show).
type popup struct {
	items    []popupItem
	sel      int // выбранный; -1 — ни один
	row, col int // где начинается дополняемое слово
	cmdline  bool
}

// cmdEvent — события командной строки, меню и сообщений; ok — событие
// отсюда.
func (s *screen) cmdEvent(name string, args []any) (ok bool, err error) {
	switch name {
	case "cmdline_show": // content, pos, firstc, prompt, indent, level, hl_id
		if len(args) < 6 {
			return true, errArgs
		}
		lv := toInt(args[5])
		if lv < 1 {
			return true, nil
		}
		c := cmdline{content: parseChunks(args[0]), pos: toInt(args[1]), firstc: toStr(args[2]),
			prompt: toStr(args[3]), indent: toInt(args[4])}
		for len(s.cmd) < lv {
			s.cmd = append(s.cmd, cmdline{})
		}
		s.cmd = s.cmd[:lv]
		s.cmd[lv-1] = c
	case "cmdline_pos": // pos, level
		if len(args) < 2 {
			return true, errArgs
		}
		if lv := toInt(args[1]); lv >= 1 && lv <= len(s.cmd) {
			s.cmd[lv-1].pos = toInt(args[0])
			s.cmd[lv-1].special = ""
		}
	case "cmdline_special_char": // c, shift, level
		if len(args) < 3 {
			return true, errArgs
		}
		if lv := toInt(args[2]); lv >= 1 && lv <= len(s.cmd) {
			s.cmd[lv-1].special = toStr(args[0])
			s.cmd[lv-1].shift, _ = args[1].(bool)
		}
	case "cmdline_hide": // level, abort
		lv := 1
		if len(args) > 0 {
			lv = toInt(args[0])
		}
		if lv >= 1 && lv <= len(s.cmd) {
			s.cmd = s.cmd[:lv-1]
		}
	case "popupmenu_show": // items, selected, row, col, grid
		if len(args) < 5 {
			return true, errArgs
		}
		list, _ := args[0].([]any)
		p := &popup{sel: toInt(args[1]), row: toInt(args[2]), col: toInt(args[3]), cmdline: toInt(args[4]) == -1}
		for _, it := range list {
			f, _ := it.([]any)
			var pi popupItem
			if len(f) > 0 {
				pi.word = toStr(f[0])
			}
			if len(f) > 1 {
				pi.kind = toStr(f[1])
			}
			if len(f) > 2 {
				pi.menu = toStr(f[2])
			}
			p.items = append(p.items, pi)
		}
		s.pum = p
	case "popupmenu_select": // selected
		if len(args) > 0 && s.pum != nil {
			s.pum.sel = toInt(args[0])
		}
	case "popupmenu_hide":
		s.pum = nil
	case "msg_show": // kind, content, replace_last, history, append, id, trigger
		if len(args) < 3 {
			return true, errArgs
		}
		s.showMessage(args)
	case "msg_clear":
		s.msgs = nil
	case "msg_history_show": // entries, prev_cmd
		if len(args) < 1 {
			return true, errArgs
		}
		list, _ := args[0].([]any)
		s.history = s.history[:0]
		for _, e := range list {
			f, _ := e.([]any)
			if len(f) >= 2 {
				s.history = append(s.history, message{kind: toStr(f[0]), chunks: parseChunks(f[1])})
			}
		}
		s.historyShown = true
	case "msg_history_clear":
		s.history, s.historyShown = nil, false
	default:
		return false, nil
	}
	return true, nil
}

// showMessage — msg_show: новое сообщение, замена прежнего (replace_last
// или тот же id) или продолжение последнего (append).
func (s *screen) showMessage(args []any) {
	msg := message{kind: toStr(args[0]), chunks: parseChunks(args[1])}
	replace, _ := args[2].(bool)
	appendTo := false
	if len(args) > 4 {
		appendTo, _ = args[4].(bool)
	}
	if len(args) > 5 {
		switch id := args[5].(type) {
		case string:
			msg.id = id
		case nil:
		default:
			if n := toInt(id); n > 0 {
				msg.id = fmt.Sprint(n)
			}
		}
	}
	switch msg.kind {
	case "empty": // :echo без текста — строка сообщений пустеет
		s.msgs = nil
		return
	case "completion": // «match 1 of 3» — меню дополнения и так видно
		return
	}
	if msg.id != "" {
		for i := range s.msgs {
			if s.msgs[i].id == msg.id {
				s.msgs[i] = msg
				return
			}
		}
	}
	n := len(s.msgs)
	switch {
	case appendTo && n > 0:
		s.msgs[n-1].chunks = append(s.msgs[n-1].chunks, msg.chunks...)
	case replace && n > 0:
		s.msgs[n-1] = msg
	default:
		s.msgs = append(s.msgs, msg)
	}
}

// clearMessages — клавиша ушла в Neovim: прежние сообщения больше не
// нужны (их место займут ответы на неё).
func (s *screen) clearMessages() { s.msgs, s.historyShown = nil, false }

// cmdActive — открыта ли командная строка; её самый глубокий уровень.
// cmdLineOn — командная строка открыта.
func (s *screen) cmdLineOn() bool {
	_, ok := s.cmdActive()
	return ok
}

func (s *screen) cmdActive() (cmdline, bool) {
	if len(s.cmd) == 0 {
		return cmdline{}, false
	}
	return s.cmd[len(s.cmd)-1], true
}

// parseChunks — куски [attr_id, text, hl_id] (hl_id может не быть).
func parseChunks(v any) []chunk {
	list, _ := v.([]any)
	out := make([]chunk, 0, len(list))
	for _, c := range list {
		f, _ := c.([]any)
		if len(f) >= 2 {
			out = append(out, chunk{attr: toInt(f[0]), text: toStr(f[1])})
		}
	}
	return out
}

func chunksText(cs []chunk) string {
	var b strings.Builder
	for _, c := range cs {
		b.WriteString(c.text)
	}
	return b.String()
}
