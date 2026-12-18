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
// Подсказки — слева в нижней линии, сообщение — справа в ней же. Справа от
// строк состояния — значок (icon.go):
//
//	─ arkancrypt ─────────────────────────────────────────
//	  status:          ◉ open  busy · nvim, bash     ▗▟█▙▖
//	  health:          ● ok                          ▐███▌
//	  data in archive: 1.2 GB                        ▝▜█▛▘
//	  home free:       48.1 GB
//	  ▲ unencrypted swap · /dev/sda2
//	─ f close · s settings · q quit ── wrong password ─
//
// Кто держит файлы — чипом у состояния, как в mnt. Оконная (--window) — в
// рамке со всех сторон, постоянного размера (window.go).

const (
	MaxW       = 72 // строчная версия не шире
	MaxHolders = 5  // больше строк держателей не показываем: «+N more»
	headRows   = 5  // строки состояния: status, health, линия, data in archive, home free
	sepRow     = 2  // где в них линия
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
	title := m.title(st)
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

// title — начало верхней линии: имя, а в настройках правее — «settings».
func (m model) title(st theme.Styles) string {
	t := st.FrameLine(1) + st.Selected.Render(" arkancrypt ")
	if m.settings && m.shownKey == nil {
		t += st.FrameLine(1) + fg(st.Gray[2], " settings ")
	}
	return t
}

func (m model) statusColor(st theme.Styles) color.Color {
	if m.statusS == theme.Inactive {
		return st.Gray[2]
	}
	return st.Color(m.statusS)
}

func fg(c color.Color, s string) string { return lipgloss.NewStyle().Foreground(c).Render(s) }

// labelW — ширина подписей строк состояния: значения — в одну колонку.
const labelW = len("data in archive: ")

// sepLine — линия-разделитель во всю ширину текста w: от левого края
// (в окне — от рамки, «├»), до значка — два знака.
func sepLine(st theme.Styles, w int) string { return st.FrameLine(max(w-2, 0)) }

// parts — строки состояния (headRows) и ошибки с предупреждениями; w —
// ширина текста (имена в чипе «busy» — сколько влезет).
func (m model) parts(st theme.Styles, w int) (head, notes []string) {
	sn := m.snap
	label := func(s string) string { return "  " + st.Dim.Render(fmt.Sprintf("%-*s", labelW, s)) }
	data := "–"
	if sn.hasUsed {
		data = strings.TrimSpace(humanSize(sn.used))
	}
	hs, hw, hd := sn.healthView()
	healthLine := label("health:") + fg(m.stateColor(st, hs), theme.Glyph(hs)+" "+hw)
	if hd != "" {
		healthLine += st.Dim.Render("  " + hd)
	}
	head = []string{
		m.statusLine(st, w),
		healthLine,
		sepLine(st, w),
		label("data in archive:") + st.Row.Render(data),
		label("home free:") + st.Row.Render(strings.TrimSpace(humanSize(sn.free))),
	}
	return head, m.noteLines(st)
}

// statusLine — строка состояния: слово цвета состояния и чипы — вопрос
// («close?», «backup?», «kill?») или кто держит файлы (как в mnt).
//
// Кто держит файлы — чип вместо слова «busy»: «◉ busy · nvim, bash»; в
// ширину w (0 — без предела) не влезают все — «nvim +1».
func (m model) statusLine(st theme.Styles, w int) string {
	state, word := m.view()
	l := "  " + st.Dim.Render(fmt.Sprintf("%-*s", labelW, "status:"))
	names := holderNames(m.snap.holders)
	if state == theme.Busy && len(names) > 0 && m.confirm == "" && m.panicAt.IsZero() && !m.panicView {
		glyph := fg(m.stateColor(st, state), theme.Glyph(state)) // пробел после — край чипа
		room := 0
		if w > 0 {
			room = max(w-lipgloss.Width(l+glyph+m.st.Chip(theme.Busy, "busy · ")), 1)
		}
		return l + glyph + m.st.Chip(theme.Busy, "busy · "+fitNames(names, room))
	}
	l += fg(m.stateColor(st, state), theme.Glyph(state)+" "+word)
	switch {
	case m.confirm != "":
		l += "  " + m.st.Chip(theme.Progress, m.confirm+"?")
	case !m.panicAt.IsZero():
		l += "  " + m.st.Chip(theme.Alert, "kill?")
	}
	return l
}

// fitNames — имена через запятую в ширину room (0 — все): не влезают —
// сколько влезет и «+N».
func fitNames(names []string, room int) string {
	all := strings.Join(names, ", ")
	if room <= 0 || len(all) <= room {
		return all
	}
	for k := len(names) - 1; k > 0; k-- {
		if l := strings.Join(names[:k], ", ") + fmt.Sprintf(" +%d", len(names)-k); len(l) <= room {
			return l
		}
	}
	return fmt.Sprintf("+%d", len(names))
}

// holderNames — имена программ, которые держат файлы, без повторов.
func holderNames(hs []holder) []string {
	var out []string
	seen := map[string]bool{}
	for _, h := range hs {
		if !seen[h.Name] {
			seen[h.Name] = true
			out = append(out, h.Name)
		}
	}
	return out
}

// holderLines — кто держит файлы (экран тревоги), не больше n строк: не
// влезают все — последняя строка «+N more». Имена и номера — колонками.
func (m model) holderLines(st theme.Styles, n int) []string {
	hs := m.snap.holders
	nameW, pidW := 0, 0
	for _, h := range hs {
		nameW, pidW = max(nameW, len(h.Name)), max(pidW, len(fmt.Sprint(h.PID)))
	}
	var out []string
	for i, h := range hs {
		if len(out) == n-1 && len(hs) > n {
			out = append(out, "  "+st.Dim.Render(fmt.Sprintf("+%d more", len(hs)-i)))
			break
		}
		if len(out) == n {
			break
		}
		out = append(out, "  "+fg(st.Color(theme.Busy), fmt.Sprintf("%s %-*s", theme.GlyphBusy, nameW, h.Name))+
			st.Dim.Render(fmt.Sprintf(" %*d  ", pidW, h.PID))+st.Row.Render(shortFile(m.snap.s.Mount, h.File)))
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

// rows — строки строчного вида шириной w: строки состояния со значком
// справа, ниже — ошибки и поля.
func (m model) rows(st theme.Styles, w int) []string {
	switch {
	case m.panicView:
		return append(m.panicRows(st, w, 2+MaxHolders+1), m.fieldLines(st, w)...)
	case m.shownKey != nil:
		return m.keyRows(st)
	case m.choosing:
		return m.restoreRows(st, 2+len(m.backups))
	case m.settings && m.form != formNone:
		return append(append(m.settingsRows(st, w), m.keysLine(st, w-1)), m.formLines(st, w)...)
	case m.settings:
		return m.settingsRows(st, w)
	}
	head, notes := m.parts(st, w)
	box := m.iconBox()
	text := append(append([]string{}, head[:sepRow]...), head[sepRow+1:]...) // линия — по месту
	icon := w-maxWidth(text)-box.cols-1 >= 2                                 // значок — только если влезает рядом с самой длинной строкой
	var rows []string
	if icon {
		head[sepRow] = sepLine(st, w-box.cols-1)
		ic := m.iconRows(st, box)
		for i, l := range head {
			rows = append(rows, l+strings.Repeat(" ", max(w-lipgloss.Width(l)-box.cols-1, 0))+ic[i])
		}
	} else {
		rows = append(rows, head...)
	}
	rows = append(rows, notes...)
	if m.asking || m.creating {
		rows = append(rows, m.keysLine(st, w-1))
	}
	return append(rows, m.fieldLines(st, w)...)
}

// keysNeeded — открыты поля паролей: над ними — раскладка и Caps Lock.
func (m model) keysNeeded() bool {
	return m.asking || m.creating || (m.settings && m.form != formNone)
}

// fieldLines — поля ввода под строками состояния: пароль, новый архив,
// пароль системы (раскладка и Caps Lock — отдельно, keysLine).
func (m model) fieldLines(st theme.Styles, w int) []string {
	var out []string
	if m.asking {
		out = append(out, m.secretLine(st, "password", m.pass, true, w))
	}
	if m.creating {
		out = append(out,
			m.secretLine(st, "password", m.pass, m.field == 0, w),
			m.secretLine(st, "repeat", m.repeat, m.field == 1, w),
			"  "+st.Dim.Render(createNote))
	}
	if m.auth != nil {
		out = append(out, m.authLine(st))
	}
	return out
}

// createNote — под полями создания: ключа восстановления пока нет, его
// добавляют в настройках (s) — архив после создания уже открыт.
const createNote = "lost password = lost data · key: s"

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
func (m model) keysLine(st theme.Styles, w int) string { return rightIn("", m.keys(st), w) }

// keys — раскладка и Caps Lock.
func (m model) keys(st theme.Styles) string {
	right := fg(st.Gray[1], theme.GlyphInactive+" caps")
	if m.caps {
		right = fg(st.Color(theme.Paused), theme.GlyphCheck+" CAPS")
	}
	if m.layout != "" {
		right = fg(st.Gray[2], m.layout) + "  " + right
	}
	return right
}

// rightIn — строка l, а справа в ширине w — right.
func rightIn(l, right string, w int) string {
	return l + strings.Repeat(" ", max(w-lipgloss.Width(l)-lipgloss.Width(right), 0)) + right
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
	case m.panicView: // убить не вышло — можно ещё раз
		return []theme.KeyHint{h("enter", "kill now"), h("esc", "cancel")}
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
