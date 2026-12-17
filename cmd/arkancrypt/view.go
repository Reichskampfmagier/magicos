package main

import (
	"fmt"
	"image/color"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"magicos/internal/theme"
)

// Окно — строчное, как minicommander: линия сверху, линия снизу, боков нет.
// Подсказки — слева в нижней линии, сообщение — справа в ней же:
//
//	─ arkancrypt ─────────────────────────────────────────
//	  status: ● open                                ▄███▄
//	  data   1.2 GB · home free  48.1 GB            █████
//	                                                ▀███▀
//	    ◉ vim 4123  ~/Depot/notes.txt
//	  ▲ unencrypted swap · /dev/sda2
//	  password  ••••▏                    Russian  ○ caps
//	─ enter open · c close · q quit ── wrong password ─

const (
	MaxW       = 72 // окно не шире
	MaxHolders = 5  // больше строк держателей не показываем: «+N more»
)

func (m model) View() tea.View {
	if m.quit {
		v := tea.NewView("")
		v.KeyboardEnhancements = theme.Keyboard
		return v
	}
	st := m.st.Pulse(m.now)
	w := MaxW
	if m.width > 0 {
		w = min(m.width, MaxW)
	}

	// Сообщение — справа в нижней линии, подсказкам — остальное место.
	tail, tailW := "", 0
	if m.status != "" {
		c := st.Gray[2]
		if m.statusS != theme.Inactive {
			c = st.Color(m.statusS)
		}
		msg := ansi.Truncate(m.status, max(w/2, 1), "…")
		tail = " " + fg(c, msg) + " " + st.FrameLine(1)
		tailW = lipgloss.Width(msg) + 3
	}
	hints := m.hints()
	bar, fits := theme.HintBar(hints, max(w-4-tailW, 0))
	rows := m.rows(st, w)
	if m.help && !fits {
		rows = nil
		for _, r := range st.HintGrid(hints, w-2) {
			rows = append(rows, "  "+r)
		}
	}

	var b strings.Builder
	title := st.FrameLine(1) + st.Selected.Render(" arkancrypt ")
	b.WriteString(title + st.FrameLine(w-lipgloss.Width(title)) + "\n")
	for _, r := range rows {
		b.WriteString(ansi.Truncate(r, w, "…") + "\n")
	}
	left := st.FrameLine(1)
	if bar != "" {
		left += " " + st.Hint.Render(bar) + " "
	}
	b.WriteString(left + st.FrameLine(w-lipgloss.Width(left)-tailW) + tail)
	if !m.window {
		b.WriteString(theme.Gap()) // в своём окне отступ снизу не нужен: высота окна задана
	}
	v := tea.NewView(b.String())
	v.KeyboardEnhancements = theme.Keyboard
	return v
}

func fg(c color.Color, s string) string { return lipgloss.NewStyle().Foreground(c).Render(s) }

// rows — строки между линиями.
func (m model) rows(st theme.Styles, w int) []string {
	sn := m.snap
	state, word := m.view()
	c := st.Color(state)
	if state == theme.Inactive {
		c = st.Gray[2]
	}

	// Слева — состояние и место, справа — крупный значок состояния.
	first := "  " + st.Dim.Render("status: ") + fg(c, theme.Glyph(state)+" "+word)
	if m.confirm {
		first += "  " + m.st.Chip(theme.Progress, "close?")
	}
	if !m.panicAt.IsZero() {
		first += "  " + m.st.Chip(theme.Alert, "kill?")
	}
	data := "   –    "
	if sn.hasUsed {
		data = humanSize(sn.used)
	}
	left := []string{
		first,
		"  " + st.Dim.Render("data ") + st.Row.Render(data) + st.Dim.Render(" · home free ") + st.Row.Render(humanSize(sn.free)),
		"",
	}
	// Значок — только если влезает рядом с самой длинной строкой.
	room := w
	for _, l := range left {
		room = min(room, w-lipgloss.Width(l)-theme.BigGlyphW-1)
	}
	big := theme.BigGlyph(theme.Glyph(state))
	var rows []string
	for i, l := range left {
		if room < 2 {
			if l != "" {
				rows = append(rows, l)
			}
			continue
		}
		rows = append(rows, l+strings.Repeat(" ", w-lipgloss.Width(l)-theme.BigGlyphW-1)+fg(c, big[i]))
	}

	// Кто держит файлы.
	for i, h := range sn.holders {
		if i == MaxHolders {
			rows = append(rows, "    "+st.Dim.Render(fmt.Sprintf("+%d more", len(sn.holders)-i)))
			break
		}
		rows = append(rows, "    "+fg(st.Color(theme.Busy), theme.GlyphBusy+" "+h.Name)+
			st.Dim.Render(fmt.Sprintf(" %d  ", h.PID))+st.Row.Render(shortFile(sn.s.Mount, h.File)))
	}

	// Ошибки и предупреждения словом.
	if m.loaded {
		errs, warns, note := sn.notes()
		for _, e := range errs {
			rows = append(rows, "  "+st.Error.Render(theme.GlyphError+" "+e))
		}
		if note != "" {
			rows = append(rows, "  "+st.Dim.Render(note))
		}
		for _, w := range warns {
			rows = append(rows, "  "+fg(st.Color(theme.Paused), theme.GlyphCheck+" "+w))
		}
	}

	if m.asking {
		// Поле не заходит под значок; раскладка и Caps Lock — над полем справа,
		// а если сразу над полем нижняя строка значка — в ней, слева от значка.
		fieldW := w
		if room >= 2 {
			fieldW = w - theme.BigGlyphW - 2
		}
		keys := m.keysLine(st, fieldW)
		if room >= 2 && len(rows) == 3 {
			rows[2] = keys + strings.Repeat(" ", w-fieldW-theme.BigGlyphW-1) + fg(c, big[2])
		} else {
			rows = append(rows, keys)
		}
		rows = append(rows, m.passLine(st, fieldW))
	}
	if m.auth != nil {
		rows = append(rows, m.authLine(st))
	}
	return rows
}

// passLine — поле пароля архива шириной w: вместо знаков — точки, как у
// пароля системы. Длинный пароль — последние точки, каретка всегда видна.
func (m model) passLine(st theme.Styles, w int) string {
	label := "  " + st.Selected.Render("password  ")
	n := min(len(m.pass.text), max(w-lipgloss.Width(label)-1, 0))
	return label + fg(st.Gray[3], strings.Repeat("•", n)) + fg(st.Blink(m.now, m.picked), theme.GlyphCaret)
}

// keysLine — раскладка и Caps Lock, прижатые вправо в ширине w: пароль,
// набранный не в той раскладке, — частая причина «wrong password».
func (m model) keysLine(st theme.Styles, w int) string {
	right := fg(st.Gray[1], theme.GlyphInactive+" caps")
	if m.caps {
		right = fg(st.Color(theme.Paused), theme.GlyphCheck+" CAPS")
	}
	if m.layout != "" {
		right = fg(st.Gray[2], m.layout) + "  " + right
	}
	return strings.Repeat(" ", max(w-lipgloss.Width(right), 0)) + right
}

func (m model) authLine(st theme.Styles) string {
	a := m.auth
	l := "  " + fg(st.Gray[1], "system password for "+a.req.User+"  ") +
		fg(st.Gray[3], strings.Repeat("•", len(a.text.text))) + fg(st.Blink(m.now, a.picked), theme.GlyphCaret)
	switch {
	case a.checking:
		l += fg(st.Gray[1], "  checking…")
	case a.err != "":
		l += fg(st.Color(theme.Error), "  "+theme.GlyphError+" "+a.err)
	}
	return l
}

// shortFile — файл внутри архива (смонтированного в mount): через
// ~/Depot, если он там.
func shortFile(mount, f string) string {
	if mount != "" && strings.HasPrefix(f, mount+"/depot") {
		return "~/Depot" + strings.TrimPrefix(f, mount+"/depot")
	}
	if mount != "" && strings.HasPrefix(f, mount) {
		return "arkancrypt" + strings.TrimPrefix(f, mount)
	}
	return f
}

// notes — что сказать словом о снимке: ошибки (коралловым), пояснение
// (серым) и предупреждения (оранжевым). Одно и то же в окне и в окошке Win+A.
func (sn snapshot) notes() (errs, warns []string, note string) {
	switch {
	case sn.err != nil:
		errs = append(errs, "udisks2 · "+firstLine(sn.err.Error()))
	case sn.s.Other:
		errs = append(errs, errOtherUser.Error())
	case sn.s.Stage == stClosed && !sn.exists:
		errs = append(errs, "no archive · arkancrypt create")
	case sn.s.half():
		note = "interrupted · enter finish opening · c close"
	case sn.ro:
		errs = append(errs, "read-only · close, free space, open again")
	}
	if sn.exists && sn.free < MinFree {
		warns = append(warns, "low space in home · "+strings.TrimSpace(humanSize(sn.free))+" free")
	}
	for _, s := range sn.swaps {
		warns = append(warns, "unencrypted swap · "+s)
	}
	return errs, warns, note
}

func (m model) hints() []theme.KeyHint {
	h := func(k, d string) theme.KeyHint { return theme.KeyHint{Key: k, Do: d} }
	switch {
	case m.auth != nil:
		return []theme.KeyHint{h("enter", "confirm"), h("esc", "cancel")}
	case m.working != "":
		return nil
	case m.asking:
		return []theme.KeyHint{h("enter", "open"), h("esc", "cancel")}
	case m.confirm:
		return []theme.KeyHint{h("enter", "close"), h("esc", "keep open")}
	case !m.panicAt.IsZero():
		return []theme.KeyHint{h("enter", "kill now"), h("win+shift+a", "kill"), h("esc", "cancel")}
	}
	var hs []theme.KeyHint
	switch m.snap.s.Stage {
	case stClosed:
		if m.snap.exists {
			hs = append(hs, h("enter", "open"))
		}
	case stLoop, stUnlocked:
		hs = append(hs, h("enter", "finish opening"), h("c", "close"))
	case stMounted:
		hs = append(hs, h("c", "close"))
	}
	return append(hs, h("q", "quit"))
}
