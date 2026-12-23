package main

import (
	"fmt"
	"image/color"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"magicos/internal/theme"
)

// Строчная версия — точно такая же, как окно (window.go), только без
// боковых линий, как в minicommander: линия сверху, линия снизу. Высота
// и ширина — те же, в узком терминале — уже:
//
//	─ arkancrypt ──────────────────────────────────────────────
//	  status:          ◉ open  busy · nvim       ┌────────────┐
//	  health:          ● ok                      │            │
//	──────────────────────────────────────       │   значок   │
//	  …                                          └────────────┘
//	─ f close · s settings · q quit ──────── wrong password ──

// MaxW — строчный вид не шире окна без боковых линий (и мастер create).
const MaxW = WindowCols - 2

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
	top, rows, bottom := m.framed(st)
	return top + "\n" + strings.Join(rows, "\n") + "\n" + bottom + theme.Gap()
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

// width — ширина строки на экране, без цветов.
func width(s string) int { return lipgloss.Width(s) }

// pad — s, дополненная пробелами до ширины w на экране.
func pad(s string, w int) string { return s + strings.Repeat(" ", max(w-width(s), 0)) }

// labelW — ширина подписей строк состояния: значения — в одну колонку.
const labelW = len("data in archive: ")

// sepLine — линия-разделитель во всю ширину текста w: от левого края
// (в окне — от рамки, «├»), до значка — два знака.
func sepLine(st theme.Styles, w int) string { return st.FrameLine(max(w-2, 0)) }

// parts — строки состояния, а под ними — ошибки и предупреждения, каждая
// своими строками; w — ширина текста (имена в чипе «busy» — сколько влезет).
func (m model) parts(st theme.Styles, w int) (head []string, notes [][]string) {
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
		label(sn.place()+" free:") + st.Row.Render(strings.TrimSpace(humanSize(sn.free))),
	}
	return head, m.noteLines(st, w)
}

// place — где лежит архив: свободное место — там.
func (sn snapshot) place() string {
	if sn.away {
		return "disk"
	}
	return "home"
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
			room = max(w-width(l+glyph+m.st.Chip(theme.Busy, "busy · ")), 1)
		}
		return l + glyph + m.st.Chip(theme.Busy, "busy · "+fitNames(names, room))
	}
	l += fg(m.stateColor(st, state), theme.Glyph(state)+" "+word)
	switch {
	case m.confirm == "close" && m.snap.s.Gone: // файла архива больше нет: закрыть — потерять всё
		l += "  " + m.st.Chip(theme.Alert, "lose all?")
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
	if room <= 0 || width(all) <= room {
		return all
	}
	for k := len(names) - 1; k > 0; k-- {
		if l := strings.Join(names[:k], ", ") + fmt.Sprintf(" +%d", len(names)-k); width(l) <= room {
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
	if len(hs) == 0 {
		hs = m.held
	}
	pid := func(h holder) string {
		if h.PID == 0 {
			return "" // смонтированное внутри архива
		}
		return " " + strconv.Itoa(h.PID)
	}
	nameW, pidW := 0, 0
	for _, h := range hs {
		nameW, pidW = max(nameW, width(h.Name)), max(pidW, len(pid(h)))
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
		out = append(out, "  "+fg(st.Color(theme.Busy), theme.GlyphBusy+" "+pad(h.Name, nameW))+
			st.Dim.Render(fmt.Sprintf("%*s  ", pidW, pid(h)))+st.Row.Render(shortFile(m.snap.s.Mount, h.File)))
	}
	return out
}

// noteLines — ошибки и предупреждения словом, каждое — строками не шире w.
func (m model) noteLines(st theme.Styles, w int) [][]string {
	if !m.loaded {
		return nil
	}
	var out [][]string
	errs, warns := m.snap.notes()
	for _, e := range errs {
		out = append(out, m.note(st, theme.Error, e, w))
	}
	for _, x := range warns {
		out = append(out, m.note(st, theme.Paused, x, w))
	}
	return out
}

// note — сообщение словом: глиф и текст цвета состояния, длинное —
// несколькими строками не шире w.
func (m model) note(st theme.Styles, state theme.State, text string, w int) []string {
	glyph := theme.GlyphCheck
	switch state {
	case theme.Error:
		glyph = theme.GlyphError
	case theme.Busy:
		glyph = theme.GlyphBusy
	case theme.Inactive:
		glyph = " "
	}
	var out []string
	for i, l := range wrap(text, w-5) {
		if i > 0 {
			glyph = " "
		}
		out = append(out, "  "+fg(m.stateColor(st, state), glyph+" "+l))
	}
	return out
}

// wrap — текст строками не шире w, по словам; слово через дефис (ssh-agent) —
// одно слово.
func wrap(text string, w int) []string {
	const dash = "\u2011" // неразрывный дефис
	lines := strings.Split(ansi.Wrap(strings.ReplaceAll(text, "-", dash), max(w, 8), ""), "\n")
	for i, l := range lines {
		lines[i] = strings.TrimSpace(strings.ReplaceAll(l, dash, "-"))
	}
	return lines
}

// fitNotes — сообщения в n строк шириной w: первое — всегда, остальные —
// сколько влезет целиком; сколько не влезло — «+N» в конце последней.
func fitNotes(st theme.Styles, notes [][]string, n, w int) []string {
	if n <= 0 {
		return nil
	}
	var out []string
	for i, rows := range notes {
		if i > 0 && len(out)+len(rows) > n {
			tail := st.Dim.Render(fmt.Sprintf("  +%d", len(notes)-i))
			last := len(out) - 1
			out[last] = ansi.Truncate(out[last], max(w-width(tail), 0), "…") + tail
			break
		}
		out = append(out, rows[:min(len(rows), n)]...)
	}
	return out
}

// statusFits — сообщение влезает в нижнюю линию шириной iw: ему — не больше
// половины, и подсказки из-за него не прячутся (в полях паролей «h help» —
// неправда: h там буква).
func (m model) statusFits(iw int) bool {
	w := width(m.status)
	if w > max(iw/2, 1) {
		return false
	}
	_, alone := theme.HintBar(m.hints(), max(iw-4, 0))
	_, both := theme.HintBar(m.hints(), max(iw-4-w-3, 0))
	return both || !alone
}

// longStatus — сообщение, которому в нижней линии мало места, — строками под
// состоянием: обрезанная ошибка ничего не говорит.
func (m model) longStatus(st theme.Styles, iw, w int) []string {
	if m.status == "" || m.statusFits(iw) {
		return nil
	}
	return m.note(st, m.statusS, m.status, w)
}

func (m model) stateColor(st theme.Styles, state theme.State) color.Color {
	if state == theme.Inactive {
		return st.Gray[2]
	}
	return st.Color(state)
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
		out = append(out, m.auth.line(st, m.now, w))
	}
	return out
}

// createNote — под полями создания: ключа восстановления пока нет, его
// добавляют в настройках, когда архив открыт.
const createNote = "lost password = lost data"

// secretLine — поле пароля шириной w: вместо знаков — точки, как у пароля
// системы. Длинный пароль — последние точки; каретка — в выбранном поле.
func (m model) secretLine(st theme.Styles, label string, f secretField, cur bool, w int) string {
	ls := st.Row
	if cur {
		ls = st.Selected
	}
	l := "  " + ls.Render(fmt.Sprintf("%-10s", label))
	l += dots(st, len(f.text), max(w-width(l)-1, 0))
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
	return l + strings.Repeat(" ", max(w-width(l)-width(right), 0)) + right
}

// shortFile — файл внутри архива (смонтированного в mount): через
// ~/Depot, если он там.
func shortFile(mount, f string) string {
	switch {
	case mount == "":
	case inside(f, mount+"/depot"):
		f = "~/Depot" + strings.TrimPrefix(f, mount+"/depot")
	case inside(f, mount):
		f = "arkancrypt" + strings.TrimPrefix(f, mount)
	}
	return theme.Safe(f)
}

// notes — что сказать словом о снимке: ошибки (коралловым) и предупреждения
// (оранжевым), важное — первым. Одно и то же в окне и в окошке Win+A, поэтому
// без клавиш: в окошке они не работают, в окне они — в подсказках.
func (sn snapshot) notes() (errs, warns []string) {
	switch {
	case sn.err != nil:
		errs = append(errs, explain(sn.err))
	case sn.s.Other:
		errs = append(errs, string(errOtherUser))
	case sn.s.Gone:
		errs = append(errs, "archive file was deleted · copy your data out: closing loses it")
	case sn.ro:
		errs = append(errs, "read-only · free space and reopen")
	case sn.fault != "" && sn.s.Stage == stClosed:
		errs = append(errs, sn.fault)
	}
	if sn.failed != "" {
		warns = append(warns, "auto-close failed · "+sn.failed)
	}
	if sn.noWatch {
		warns = append(warns, "auto-close is not running")
	}
	if sn.exists && sn.free < MinFree {
		warns = append(warns, "low space · "+strings.TrimSpace(humanSize(sn.free))+" free")
	}
	if sn.depot != "" {
		warns = append(warns, sn.depot)
	}
	if sn.idleWait {
		warns = append(warns, "idle close waits · files in use")
	}
	if sn.noIdle {
		warns = append(warns, "idle close can't work here")
	}
	for _, s := range sn.swaps {
		warns = append(warns, "unencrypted swap · "+theme.Safe(s))
	}
	return errs, warns
}

func (m model) hints() []theme.KeyHint {
	h := func(k, d string) theme.KeyHint { return theme.KeyHint{Key: k, Do: d} }
	switch {
	case m.auth != nil:
		return []theme.KeyHint{h("enter", "confirm"), h("esc", "cancel")}
	case m.working != "":
		if m.cancel != nil && !m.stopping {
			return []theme.KeyHint{h("esc", "cancel")}
		}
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
	case m.confirm == "open":
		return []theme.KeyHint{h("enter", "open"), h("esc", "cancel")}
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
	sn := m.snap
	switch {
	case !m.loaded, sn.err != nil, sn.s.Other: // делать нечего
	case sn.s.Stage == stClosed:
		switch {
		case !sn.exists:
			hs = append(hs, h("f", "create"))
		case sn.fault == "":
			hs = append(hs, h("f", "open"))
		}
		if m.canBackup() {
			hs = append(hs, h("b", "backup"))
		}
		if m.canRestore() {
			hs = append(hs, h("r", "restore"))
		}
	case sn.s.half():
		hs = append(hs, h("o", "finish opening"), h("f", "close"))
	default:
		hs = append(hs, h("f", "close"))
	}
	if m.canSettings() {
		hs = append(hs, h("s", "settings"))
	}
	return append(hs, h("q", "quit"))
}
