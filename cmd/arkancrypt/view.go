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
	b.WriteString(theme.Gap())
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
			st.Dim.Render(fmt.Sprintf(" %d  ", h.PID))+st.Row.Render(m.shortFile(h.File)))
	}

	// Предупреждения и подсказки словом.
	warn := func(s string) { rows = append(rows, "  "+fg(st.Color(theme.Paused), theme.GlyphCheck+" "+s)) }
	switch {
	case !m.loaded:
	case sn.err != nil:
		rows = append(rows, "  "+st.Error.Render(theme.GlyphError+" udisks2 · "+firstLine(sn.err.Error())))
	case sn.s.Other:
		rows = append(rows, "  "+st.Error.Render(theme.GlyphError+" "+errOtherUser.Error()))
	case sn.s.Stage == stClosed && !sn.exists:
		rows = append(rows, "  "+st.Error.Render(theme.GlyphError+" no archive · arkancrypt create"))
	case sn.s.half():
		rows = append(rows, "  "+st.Dim.Render("interrupted · enter finish opening · c close"))
	case sn.ro:
		rows = append(rows, "  "+st.Error.Render(theme.GlyphError+" read-only · close, free space, open again"))
	}
	if m.loaded && sn.exists && sn.free < MinFree {
		warn("low space in home · " + strings.TrimSpace(humanSize(sn.free)) + " free")
	}
	for _, s := range sn.swaps {
		warn("unencrypted swap · " + s)
	}

	if m.asking {
		rows = append(rows, m.passLine(st, w))
	}
	if m.auth != nil {
		rows = append(rows, m.authLine(st))
	}
	return rows
}

// passLine — поле пароля архива: вместо знаков — точки, как у пароля системы.
// Справа — раскладка и Caps Lock: пароль, набранный не в той раскладке,
// — частая причина «wrong password».
func (m model) passLine(st theme.Styles, w int) string {
	l := "  " + st.Selected.Render("password  ") + fg(st.Gray[3], strings.Repeat("•", len(m.pass.text))) +
		fg(st.Blink(m.now, m.picked), theme.GlyphCaret)
	caps := fg(st.Gray[1], theme.GlyphInactive+" caps")
	if m.caps {
		caps = fg(st.Color(theme.Paused), theme.GlyphCheck+" CAPS")
	}
	right := caps + " "
	if m.layout != "" {
		right = fg(st.Gray[2], m.layout) + "  " + right
	}
	pad := w - lipgloss.Width(l) - lipgloss.Width(right)
	return l + strings.Repeat(" ", max(pad, 1)) + right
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

// shortFile — файл внутри архива: через ~/Depot, если он там.
func (m model) shortFile(f string) string {
	mount := m.snap.s.Mount
	if mount != "" && strings.HasPrefix(f, mount+"/depot") {
		return "~/Depot" + strings.TrimPrefix(f, mount+"/depot")
	}
	if mount != "" && strings.HasPrefix(f, mount) {
		return "arkancrypt" + strings.TrimPrefix(f, mount)
	}
	return f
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
