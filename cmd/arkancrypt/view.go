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

// Строчная версия — как minicommander: линия сверху, линия снизу, боков нет.
// Подсказки — слева в нижней линии, сообщение — справа в ней же:
//
//	─ arkancrypt ─────────────────────────────────────────
//	  status: ● open                                ▄███▄
//	  data   1.2 GB · home free  48.1 GB            █████
//	                                                ▀███▀
//	    ◉ vim 4123  ~/Depot/notes.txt
//	  ▲ unencrypted swap · /dev/sda2
//	─ enter open · c close · q quit ── wrong password ─
//
// Оконная (--window) — в рамке со всех сторон, постоянного размера (window.go).

const (
	MaxW       = 72 // строчная версия не шире
	MaxHolders = 5  // больше строк держателей не показываем: «+N more»
)

func (m model) View() tea.View {
	var v tea.View
	switch {
	case m.quit:
		v = tea.NewView("")
	case m.window:
		v = tea.NewView(m.windowView())
	default:
		v = tea.NewView(m.inlineView())
	}
	v.AltScreen = m.window || m.shownKey != nil // ключ восстановления — не в прокрутку терминала
	v.KeyboardEnhancements = theme.Keyboard
	return v
}

func (m model) inlineView() string {
	st := m.st.Pulse(m.now)
	w := MaxW
	if m.width > 0 {
		w = min(m.width, MaxW)
	}

	// Сообщение — справа в нижней линии, подсказкам — остальное место.
	tail, tailW := "", 0
	if m.status != "" {
		msg := ansi.Truncate(m.status, max(w/2, 1), "…")
		tail = " " + fg(m.statusColor(st), msg) + " " + st.FrameLine(1)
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
	return b.String()
}

func (m model) statusColor(st theme.Styles) color.Color {
	if m.statusS == theme.Inactive {
		return st.Gray[2]
	}
	return st.Color(m.statusS)
}

func fg(c color.Color, s string) string { return lipgloss.NewStyle().Foreground(c).Render(s) }

// parts — содержимое без раскладки по ширине: head — строки слева от
// крупного значка (состояние, место, пустая), rest — держатели, ошибки,
// предупреждения, fields — есть ли поля пароля (они тянутся по ширине).
func (m model) parts(st theme.Styles) (head, rest []string, fields bool) {
	sn := m.snap
	state, word := m.view()
	first := "  " + st.Dim.Render("status: ") + fg(m.stateColor(st, state), theme.Glyph(state)+" "+word)
	if m.confirm != "" {
		first += "  " + m.st.Chip(theme.Progress, m.confirm+"?")
	}
	if !m.panicAt.IsZero() {
		first += "  " + m.st.Chip(theme.Alert, "kill?")
	}
	data := "   –    "
	if sn.hasUsed {
		data = humanSize(sn.used)
	}
	head = []string{
		first,
		"  " + st.Dim.Render("data ") + st.Row.Render(data) + st.Dim.Render(" · home free ") + st.Row.Render(humanSize(sn.free)),
		"",
	}

	rest = append(m.holderLines(st, MaxHolders+1), m.noteLines(st)...)
	return head, rest, m.asking || m.creating
}

// holderLines — кто держит файлы, не больше n строк: не влезают все —
// последняя строка «+N more».
func (m model) holderLines(st theme.Styles, n int) []string {
	hs := m.snap.holders
	var out []string
	for i, h := range hs {
		if len(out) == n-1 && len(hs) > n {
			out = append(out, "    "+st.Dim.Render(fmt.Sprintf("+%d more", len(hs)-i)))
			break
		}
		if len(out) == n {
			break
		}
		out = append(out, "    "+fg(st.Color(theme.Busy), theme.GlyphBusy+" "+h.Name)+
			st.Dim.Render(fmt.Sprintf(" %d  ", h.PID))+st.Row.Render(shortFile(m.snap.s.Mount, h.File)))
	}
	return out
}

// noteLines — ошибки и предупреждения словом.
func (m model) noteLines(st theme.Styles) []string {
	if !m.loaded {
		return nil
	}
	var out []string
	errs, warns := m.snap.notes()
	for _, e := range errs {
		out = append(out, "  "+st.Error.Render(theme.GlyphError+" "+e))
	}
	for _, w := range warns {
		out = append(out, "  "+fg(st.Color(theme.Paused), theme.GlyphCheck+" "+w))
	}
	return out
}

func (m model) stateColor(st theme.Styles, state theme.State) color.Color {
	if state == theme.Inactive {
		return st.Gray[2]
	}
	return st.Color(state)
}

// rows — строки шириной w: слева — head, справа от них — крупный значок
// состояния (если влезает), ниже — остальное и поля пароля.
func (m model) rows(st theme.Styles, w int) []string {
	switch {
	case m.shownKey != nil:
		return m.keyRows(st)
	case m.choosing:
		return m.restoreRows(st, 2+len(m.backups))
	case m.settings && m.form != formNone:
		return append(m.settingsRows(st, w), m.formLines(st, w)...)
	case m.settings:
		return m.settingsRows(st, w)
	}
	head, rest, fields := m.parts(st)
	state, _ := m.view()
	c := m.stateColor(st, state)
	gw := theme.BigGlyphW
	glyph := w-maxWidth(head)-gw-1 >= 2 // значок — только если влезает рядом с самой длинной строкой

	// Поля не заходят под значок; раскладка и Caps Lock — над полями справа,
	// а если сразу над ними нижняя строка значка — в ней, слева от значка.
	fieldW := w
	if glyph {
		fieldW = w - gw - 2
	}
	keys := ""
	if fields {
		keys = m.keysLine(st, fieldW)
		if glyph && len(rest) == 0 {
			head[2], keys = keys, ""
		}
	}

	var rows []string
	big := theme.BigGlyph(theme.Glyph(state))
	for i, l := range head {
		if !glyph {
			if l != "" {
				rows = append(rows, l)
			}
			continue
		}
		rows = append(rows, l+strings.Repeat(" ", max(w-lipgloss.Width(l)-gw-1, 0))+fg(c, big[i]))
	}
	rows = append(rows, rest...)
	if keys != "" {
		rows = append(rows, keys)
	}
	if m.asking {
		rows = append(rows, m.secretLine(st, "password", m.pass, true, fieldW))
	}
	if m.creating {
		rows = append(rows,
			m.secretLine(st, "password", m.pass, m.field == 0, fieldW),
			m.secretLine(st, "repeat", m.repeat, m.field == 1, fieldW),
			"  "+st.Dim.Render(createNote))
	}
	if m.auth != nil {
		rows = append(rows, m.authLine(st))
	}
	return rows
}

// createNote — под полями создания: ключа восстановления пока нет, его
// добавляют в настройках открытого архива.
const createNote = "forgotten password = lost data · recovery key: s, when open"

func maxWidth(ls []string) int {
	n := 0
	for _, l := range ls {
		n = max(n, lipgloss.Width(l))
	}
	return n
}

// secretLine — поле пароля шириной w: вместо знаков — точки, как у пароля
// системы. Длинный пароль — последние точки; каретка — в выбранном поле.
func (m model) secretLine(st theme.Styles, label string, f secretField, cur bool, w int) string {
	ls := st.Row
	if cur {
		ls = st.Selected
	}
	l := "  " + ls.Render(fmt.Sprintf("%-10s", label))
	n := min(len(f.text), max(w-lipgloss.Width(l)-1, 0))
	l += fg(st.Gray[3], strings.Repeat("•", n))
	if cur {
		l += fg(st.Blink(m.now, m.picked), theme.GlyphCaret)
	}
	return l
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

// notes — что сказать словом о снимке: ошибки (коралловым) и предупреждения
// (оранжевым). Одно и то же в окне и в окошке Win+A, поэтому без клавиш:
// в окошке они не работают, в окне они — в подсказках.
func (sn snapshot) notes() (errs, warns []string) {
	switch {
	case sn.err != nil:
		errs = append(errs, "udisks2 · "+firstLine(sn.err.Error()))
	case sn.s.Other:
		errs = append(errs, errOtherUser.Error())
	case sn.ro:
		errs = append(errs, "read-only · close, free space, open again")
	}
	if sn.exists && sn.free < MinFree {
		warns = append(warns, "low space in home · "+strings.TrimSpace(humanSize(sn.free))+" free")
	}
	if sn.idleWait {
		warns = append(warns, "idle close waits · files in use")
	}
	for _, s := range sn.swaps {
		warns = append(warns, "unencrypted swap · "+s)
	}
	return errs, warns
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
	case m.creating && m.field == 0:
		return []theme.KeyHint{h("enter", "next"), h("↑↓", "field"), h("esc", "cancel")}
	case m.creating:
		return []theme.KeyHint{h("enter", "create"), h("↑↓", "field"), h("esc", "cancel")}
	case m.shownKey != nil:
		return []theme.KeyHint{h("enter", "written down")}
	case m.choosing:
		return m.chooseHints()
	case m.confirm == "backup":
		return []theme.KeyHint{h("enter", "back up"), h("esc", "cancel")}
	case m.confirm != "":
		return []theme.KeyHint{h("enter", "close"), h("esc", "keep open")}
	case !m.panicAt.IsZero():
		return []theme.KeyHint{h("enter", "kill now"), h("ctrl+win+a", "kill"), h("esc", "cancel")}
	case m.settings:
		return m.settingsHints()
	}
	var hs []theme.KeyHint
	switch m.snap.s.Stage {
	case stClosed:
		if m.snap.exists {
			hs = append(hs, h("f", "open"))
		} else if m.loaded && m.snap.err == nil {
			hs = append(hs, h("f", "create"))
		}
		if m.canBackup() {
			hs = append(hs, h("b", "backup"))
		}
		if m.canRestore() {
			hs = append(hs, h("r", "restore"))
		}
	case stLoop, stUnlocked:
		hs = append(hs, h("enter", "finish opening"), h("f", "close"))
	case stMounted:
		hs = append(hs, h("f", "close"))
	}
	if m.canSettings() {
		hs = append(hs, h("s", "settings"))
	}
	return append(hs, h("q", "quit"))
}
