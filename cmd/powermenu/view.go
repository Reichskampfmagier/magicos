package main

import (
	"fmt"
	"image/color"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"magicos/internal/polkit"
	"magicos/internal/power"
	"magicos/internal/theme"
)

// authField — поле пароля системы под меню: его просит polkit, когда
// назначают действие с обновлением.
type authField struct {
	req      polkit.Request
	text     []rune
	picked   time.Time
	checking bool   // пароль отправили — ждём ответ
	err      string // прошлая попытка не удалась
}

// wipe затирает введённое.
func (a *authField) wipe() {
	for i := range a.text {
		a.text[i] = 0
	}
	a.text = a.text[:0]
}

// nameW — ширина колонки имён действий.
func nameW() int {
	w := 0
	for _, a := range power.Actions {
		w = max(w, len(a.Name()))
	}
	return w
}

// countdown — оставшееся время: 1:12:05, 4:05.
func countdown(d time.Duration) string {
	s := int(max(d, 0).Round(time.Second) / time.Second)
	if s >= 3600 {
		return fmt.Sprintf("%d:%02d:%02d", s/3600, s/60%60, s%60)
	}
	return fmt.Sprintf("%d:%02d", s/60, s%60)
}

func (m model) View() tea.View {
	if m.quit {
		v := tea.NewView("") // пустой кадр — меню стирается
		v.KeyboardEnhancements = theme.Keyboard
		return v
	}
	st := m.st.Pulse(m.now)
	w := m.width
	if w <= 0 {
		w = 80
	}
	if m.window {
		v := tea.NewView(m.panel(st))
		v.AltScreen = true                      // окно — целиком наше
		v.KeyboardEnhancements = theme.Keyboard // клавиши на любой раскладке
		return v
	}

	body := m.body(st, w)
	hints := m.hints()
	bar, fits := theme.HintBar(hints, w-2)
	if m.help && !fits {
		body = st.HintGrid(hints, w-2)
	}
	var b strings.Builder
	for _, l := range body {
		b.WriteString(ansi.Truncate(l, w, "…") + "\n")
	}
	b.WriteString("  " + st.Hint.Render(bar))
	b.WriteString(theme.Gap()) // окно чуть выше низа терминала
	v := tea.NewView(b.String())
	v.KeyboardEnhancements = theme.Keyboard // клавиши на любой раскладке
	return v
}

// body — содержимое без подсказок клавиш: верхний блок, список и блок
// выбранного или экран выполнения, поле пароля и строка статуса. w —
// ширина экрана: блоки не шире w-2.
func (m model) body(st theme.Styles, w int) []string {
	// Ширина блоков — по самой широкой строке, но не шире окна: до неё
	// тянутся полоса статуса, выбранное действие, линии и шкала. В окне
	// (--window) блоки — во всю его ширину, до рамки.
	fit := func(n int) int {
		if m.window {
			return w - 2
		}
		return min(n, w-2)
	}
	var body []string
	if m.executing() {
		bw := fit(max(widest(m.topLines(st, 0), m.execLines(st, 0)), ExecMinW))
		body = slices.Concat(m.topLines(st, bw), []string{sepLine(st, bw)}, m.execLines(st, bw))
	} else {
		block := m.blockLines(st)
		bw := fit(widest(m.topLines(st, 0), m.listLines(st, 0), block))
		sep := sepLine(st, bw)
		body = slices.Concat(m.topLines(st, bw), []string{sep}, m.listLines(st, bw), []string{sep}, block)
	}
	if m.auth != nil {
		body = append(body, m.authLine(st))
	}
	if m.status != "" {
		s := st.Dim
		if m.statusS != theme.Inactive {
			s = lipgloss.NewStyle().Foreground(st.Color(m.statusS))
		}
		body = append(body, "  "+s.Render(m.status))
	}
	return body
}

// Окно (--window): рамка, внутри поле в знак слева и справа и пустая
// строка сверху и снизу. Размер окна (служба magicos-powermenu) — такой,
// чтобы меню влезало целиком при любом выборе: это проверяет
// TestWindowFits.
const (
	WindowMargin    = 4 // знаков по бокам: рамка и поле с каждой стороны
	WindowFrameRows = 4 // строк сверху и снизу: рамка и пустая строка
)

// panel — окно (--window), как у clock: рамка theme.Panel, имя в верхней
// линии, подсказки клавиш — по центру нижней. Меню — во всю ширину внутри
// полей; то, что всё же не влезло (длинная ошибка, имя пакета), обрезается
// «…». Подсказки не влезли — «h help», и пока h зажата, они сеткой на
// месте меню.
func (m model) panel(st theme.Styles) string {
	w, h := max(m.width, WindowMargin+2), max(m.height-2, 0)
	iw := w - 2
	body := m.body(st, w-WindowMargin+2)
	hints := m.hints()
	bar, fits := theme.HintBar(hints, iw-2)
	if m.help && !fits {
		body = nil
		for _, l := range st.HintGrid(hints, iw-4) {
			body = append(body, "  "+l)
		}
	}
	rows := []string{""}
	for _, l := range body {
		rows = append(rows, " "+ansi.Truncate(l, iw-2, "…")) // поля: курсор не прилипает к рамке
	}
	for len(rows) < h {
		rows = append(rows, "")
	}
	top := st.Tabs([]theme.Tab{{Name: "powermenu"}}, 0, iw)
	return st.Panel(w, top, rows[:min(len(rows), h)], st.FrameLabel(iw, " "+st.Hint.Render(bar)+" "))
}

// listLines — список действий. Глифов нет: состояние — в верхнем
// блоке. Выбранное действие — инверсией во всю ширину w, как выбранная
// сеть в wifi.
func (m model) listLines(st theme.Styles, w int) []string {
	var out []string
	inList := m.opts == nil || !m.opts.inside
	for i, a := range m.actions() {
		out = append(out, m.actionLine(st, a, inList && i == m.cursor, w))
	}
	return out
}

// actionLine — строка действия a; cursor — курсор › и подсветка фона.
// Выбранное действие — инверсией во всю ширину w.
func (m model) actionLine(st theme.Styles, a power.Action, cursor bool, w int) string {
	name := a.Name() + strings.Repeat(" ", nameW()-len(a.Name()))
	if m.opts != nil && m.opts.action == a {
		inv := lipgloss.NewStyle().Foreground(st.Bg).Background(st.Gray[3])
		lead := " "
		if cursor {
			lead = theme.GlyphCursor
		}
		l := inv.Render(lead + " " + name)
		return l + inv.Render(strings.Repeat(" ", max(w-lipgloss.Width(l), 0)))
	}
	if !cursor {
		return "  " + st.Row.Render(name)
	}
	return st.Cursor.Render(theme.GlyphCursor) + st.Highlight(theme.Inactive).Render(" "+name+" ")
}

// ExecMinW — самая узкая ширина экрана выполнения: чтобы шкале было где
// расти.
const ExecMinW = 56

// Экран выполнения — под верхним блоком то, что идёт сейчас. Ждём
// таймера:
//
//	reboot at 23:00 · update first                  left 41m 12s
//	22:10     22:20     22:30     22:40     22:50     23:00
//	━━━━━━━━━━━┃·······································▲·····
//
// Шкала — как шкала дня в clock (timeStrip): от момента назначения до
// срабатывания с запасом по краям, срок — оранжевый ▲. Идёт обновление — этапы pacman по строкам:
//
//	✓ sync
//	✓ packages   37 to upgrade · 412.00 MiB
//	◌ download   ━━━━━━━━━━━━──────── 17 / 37
//	○ install
//	○ hooks
//	  log  linux-7.2.10-1-x86_64 downloading...
//
// Пройденный этап — тёмно-зелёный ✓, текущий мигает оранжевым,
// предстоящие — серые ○; этап, на котором упало, — коралловый «!».

// execLines — строки экрана выполнения шириной w (0 — для замера).
func (m model) execLines(st theme.Styles, w int) []string {
	p := m.shown()
	ask := ""
	if m.asking {
		q := "cancel?"
		if p.Status == power.Failed {
			q = "dismiss?"
		}
		ask = " " + m.st.Chip(theme.Progress, q) // вопрос не мигает
	}
	switch {
	case p.Status == power.Waiting:
		return m.timerLines(st, p, w, ask)
	case p.Update:
		out := m.updateLines(st, p)
		out[0] += ask
		return out
	}
	return []string{"  " + st.Selected.Render(doingNow[p.Action])}
}

// timerLines — ожидание таймера: срок, сколько осталось и шкала; ask —
// вопрос справа, в пределах ширины w.
func (m model) timerLines(st theme.Styles, p *power.Pending, w int, ask string) []string {
	fg := func(c color.Color) lipgloss.Style { return lipgloss.NewStyle().Foreground(c) }
	left := st.Selected.Render(p.Action.Name()) + st.Header.Render(" at ") + st.Selected.Render(p.When.Format("15:04"))
	if p.Update {
		left += st.Header.Render(" · update first")
	}
	if p.Locked {
		left += st.Header.Render(" · can't be canceled")
	}
	right := st.Header.Render("left ") + fg(m.st.Progress).Render(remaining(p.When.Sub(m.now))) + ask
	l := "  " + left
	l += strings.Repeat(" ", max(w-lipgloss.Width(l)-lipgloss.Width(right), 2)) + right
	out := []string{l}
	if p.Since.IsZero() || !p.When.After(p.Since) || w-2 < 20 {
		return out
	}
	return append(out, m.timeStrip(st, w-2, p.Since, p.When)...)
}

// Шкала времени таймера — как шкала дня в clock: сверху подписи, на
// шкале точки (на отметках подписей — ярче), прошедшее — линией, сейчас —
// «┃», срок — оранжевый ▲. Охватывает срок с запасом StripPad с каждой
// стороны.
//
//	22:10     22:20     22:30     22:40     22:50     23:00
//	━━━━━━━━━━━┃·······································▲·····

// StripPad — запас шкалы по краям, в долях срока.
const StripPad = 0.1

// stripSteps — шаги подписей, от мелкого к крупному.
var stripSteps = []time.Duration{
	time.Minute, 2 * time.Minute, 5 * time.Minute, 10 * time.Minute, 15 * time.Minute, 30 * time.Minute,
	time.Hour, 2 * time.Hour, 3 * time.Hour, 6 * time.Hour,
}

// StripLabelGap — сколько знаков минимум от начала подписи до следующей.
const StripLabelGap = 8

// timeStrip — две строки шириной n после отступа: подписи и шкала от
// since до when.
func (m model) timeStrip(st theme.Styles, n int, since, when time.Time) []string {
	pad := time.Duration(float64(when.Sub(since)) * StripPad)
	from, to := since.Add(-pad), when.Add(pad)
	per := float64(to.Sub(from)) / float64(n) // времени на знак
	pos := func(t time.Time) int { return int(float64(t.Sub(from)) / per) }
	step := stripSteps[len(stripSteps)-1]
	for _, s := range stripSteps {
		if float64(s)/per >= StripLabelGap {
			step = s
			break
		}
	}
	row := make([]cell, n)
	labels := make([]cell, n)
	for i := range n {
		row[i] = cell{'·', st.Shade(st.Gray[0])}
		labels[i] = cell{' ', nil}
		if !from.Add(time.Duration(float64(i+1) * per)).After(m.now) {
			row[i] = cell{'━', st.Shade(st.Gray[1])}
		}
	}
	for t := from.Truncate(step); !t.After(to); t = t.Add(step) {
		p := pos(t)
		if t.Before(from) || p >= n {
			continue
		}
		if row[p].r == '·' {
			row[p].c = st.Gray[0]
		}
		if p+5 <= n {
			for j, r := range t.Format("15:04") {
				labels[p+j] = cell{r, st.Gray[0]}
			}
		}
	}
	if p := pos(m.now); p >= 0 && p < n {
		row[p] = cell{'┃', st.Gray[3]}
	}
	if p := pos(when); p >= 0 && p < n {
		row[p] = cell{'▲', m.st.Progress}
	}
	return []string{"  " + renderCells(labels), "  " + renderCells(row)}
}

// cell — знак шкалы и его цвет.
type cell struct {
	r rune
	c color.Color
}

// renderCells — знаки подряд, соседние одного цвета — одним куском.
func renderCells(cs []cell) string {
	var b strings.Builder
	for i := 0; i < len(cs); {
		j := i
		var run []rune
		for j < len(cs) && cs[j].c == cs[i].c {
			run = append(run, cs[j].r)
			j++
		}
		b.WriteString(lipgloss.NewStyle().Foreground(cs[i].c).Render(string(run)))
		i = j
	}
	return b.String()
}

// remaining — сколько осталось: 1h 41m, 41m 12s, 12s.
func remaining(d time.Duration) string {
	s := int(max(d, 0).Round(time.Second) / time.Second)
	switch {
	case s >= 3600:
		return fmt.Sprintf("%dh %02dm", s/3600, s/60%60)
	case s >= 60:
		return fmt.Sprintf("%dm %02ds", s/60, s%60)
	}
	return fmt.Sprintf("%ds", s)
}

// StageBar — ширина шкалы текущего этапа.
const StageBar = 20

// updateLines — ход обновления по этапам pacman и последняя строка вывода.
func (m model) updateLines(st theme.Styles, p *power.Pending) []string {
	fg := func(c color.Color) lipgloss.Style { return lipgloss.NewStyle().Foreground(c) }
	pr := power.ParseProgress(m.log)
	failed := p.Status == power.Failed
	bar := func(done, total int) string {
		k := 0
		if total > 0 {
			k = min(done*StageBar/total, StageBar)
		}
		return fg(m.st.Progress).Render(strings.Repeat("━", k)) + fg(st.Gray[0]).Render(strings.Repeat("─", StageBar-k))
	}
	var out []string
	for _, s := range power.Stages {
		var glyph, info string
		name := s.Name() + strings.Repeat(" ", 11-len(s.Name()))
		switch {
		case s < pr.Stage:
			glyph, name = fg(m.st.Shade(m.st.Active)).Render(theme.GlyphDone), st.Header.Render(name)
			switch s {
			case power.StagePackages:
				info = packagesInfo(pr)
			case power.StageDownload, power.StageInstall:
				if pr.Packages > 0 {
					info = fmt.Sprintf("%d / %d", pr.Packages, pr.Packages)
				}
			}
		case s == pr.Stage && failed:
			glyph, name = fg(m.st.Color(theme.Error)).Render(theme.GlyphError), st.Selected.Render(name)
			info = fg(m.st.Color(theme.Error)).Render(pr.Err)
		case s == pr.Stage:
			glyph = fg(m.st.SlowBlink(m.now, m.st.Progress)).Render(theme.GlyphProgress)
			name = st.Selected.Render(name)
			switch s {
			case power.StagePackages:
				info = st.Header.Render(packagesInfo(pr))
			case power.StageDownload:
				info = bar(pr.Got, pr.Packages) + st.Header.Render(fmt.Sprintf(" %d / %d", pr.Got, pr.Packages))
			case power.StageInstall, power.StageHooks:
				info = bar(pr.Done, pr.Total) + st.Header.Render(fmt.Sprintf(" %d / %d  ", pr.Done, pr.Total)) + st.Selected.Render(pr.Doing)
			}
		default:
			glyph, name = fg(st.Gray[0]).Render(theme.GlyphInactive), st.Dim.Render(name)
		}
		out = append(out, "  "+glyph+" "+name+info)
	}
	if pr.Last != "" && !failed {
		out = append(out, "    "+st.Dim.Render("log  "+pr.Last))
	}
	return out
}

// packagesInfo — сколько пакетов и сколько качать.
func packagesInfo(pr power.Progress) string {
	if pr.Packages == 0 {
		return ""
	}
	s := fmt.Sprintf("%d to upgrade", pr.Packages)
	if pr.Size != "" {
		s += " · " + pr.Size
	}
	return s
}

// doingNow — что происходит, когда действие уже выполняется.
var doingNow = map[power.Action]string{
	power.Logout: "logging out…", power.Suspend: "suspending…",
	power.Reboot: "rebooting…", power.Poweroff: "powering off…",
}

// allFields — все строки, какие бывают в блоке: по ним ширина подписей,
// чтобы кнопки не сдвигались от действия к действию.
var allFields = []field{fConfirm, fWhen, fUpdate, fOnError, fAutosleep}

// blockLines — блок выбранного: строка action (выбранное и confirm
// справа) и строки параметров. Строка под курсором — с подсветкой фона,
// одной длины у всех строк блока; confirm — зелёный: он выполняет
// действие. Без выбора — только «action: none».
func (m model) blockLines(st theme.Styles) []string {
	o := m.opts
	lw := 0
	for _, f := range allFields {
		lw = max(lw, len(f.label()))
	}
	labelCol := func(f field) string { return f.label() + strings.Repeat(" ", lw-len(f.label())+2) }
	const lead = " " // после колонки курсора

	if o == nil {
		// confirm на месте, но тусклый: выполнять пока нечего.
		return []string{" " + lead + st.Header.Render(labelCol(fConfirm)) + st.Dim.Render("none") +
			strings.Repeat(" ", 4+len("poweroff")-len("none")-1) + st.Button(theme.Inactive, "confirm", false)}
	}
	// Ширина блока — по самой длинной строке.
	name := o.action.Name()
	const gap = 4 // между выбранным и confirm
	full := len(lead) + lw + 2 + len(name) + gap + len(" confirm ")
	for _, f := range o.fields() {
		if f.param() {
			full = max(full, len(lead)+lipgloss.Width(labelCol(f))+lipgloss.Width(m.buttons(st, f, false, " ")))
		}
	}
	confirmGap := strings.Repeat(" ", full-len(lead)-lw-2-len(name)-len(" confirm "))

	var out []string
	for i, f := range o.fields() {
		cur := o.inside && i == o.row
		var l string
		switch {
		case f == fConfirm && cur:
			hl := st.Highlight(theme.Active)
			l = st.Cursor.Render(theme.GlyphCursor) + hl.Render(lead+labelCol(f)+name+confirmGap) +
				st.Button(theme.Active, "confirm", true) + hl.Render(" ")
		case f == fConfirm:
			l = " " + lead + st.Header.Render(labelCol(f)) + st.Selected.Render(name) + confirmGap +
				st.Button(theme.Active, "confirm", true)
		case cur:
			hl := st.Highlight(theme.Inactive)
			btns := m.buttons(st, f, true, hl.Render(" "))
			w := len(lead) + lipgloss.Width(labelCol(f)) + lipgloss.Width(btns)
			l = st.Cursor.Render(theme.GlyphCursor) + hl.Render(lead+labelCol(f)) + btns + hl.Render(strings.Repeat(" ", full-w)+" ")
		default:
			l = " " + lead + st.Header.Render(labelCol(f)) + m.buttons(st, f, false, " ")
		}
		if f == fConfirm && m.busy {
			l += "  " + lipgloss.NewStyle().Foreground(st.Color(theme.Progress)).Render("working…")
		}
		out = append(out, l)
	}
	return out
}

// buttons — ряд кнопок строки f через разделитель sep; cur — строка
// выбрана.
func (m model) buttons(st theme.Styles, f field, cur bool, sep string) string {
	o := m.opts
	type btn struct {
		st    theme.State
		label string
		on    bool
	}
	var bs []btn
	switch f {
	case fWhen:
		bs = []btn{{theme.Active, "now", o.when == power.Now},
			{theme.Progress, fmt.Sprintf("in %02d:%02d", o.in/100, o.in%100), o.when == power.In},
			{theme.Progress, fmt.Sprintf("at %02d:%02d", o.at/100, o.at%100), o.when == power.At}}
	case fUpdate:
		bs = []btn{{theme.Inactive, "off", !o.update}, {theme.Active, "on", o.update}}
	case fOnError:
		// Оба положения оранжевые: это запасной путь на случай сбоя. В
		// принудительном меню отмены нет — только продолжить.
		bs = []btn{{theme.Paused, "cancel", o.onErr == power.StopOnError},
			{theme.Paused, o.action.Name() + " anyway", o.onErr == power.GoOnError}}
		if o.forced {
			bs = bs[1:]
		}
	case fAutosleep:
		bs = []btn{{theme.Inactive, "off", o.autosleep == power.AutosleepOff},
			{theme.Active, "once", o.autosleep == power.AutosleepOnce},
			{theme.Active, "always", o.autosleep == power.AutosleepAlways}}
	}
	parts := make([]string, len(bs))
	for i, b := range bs {
		// Время, которое сейчас вводится, коротко гаснет раз в секунду.
		if f == fWhen && i > 0 && b.on && cur && !theme.BlinkOn(m.now, o.picked) {
			parts[i] = m.st.ButtonFaded(b.st, b.label, b.on)
			continue
		}
		parts[i] = m.st.Button(b.st, b.label, b.on)
	}
	return strings.Join(parts, sep)
}

// authLine — поле пароля системы.
func (m model) authLine(st theme.Styles) string {
	a := m.auth
	fg := func(c color.Color, s string) string { return lipgloss.NewStyle().Foreground(c).Render(s) }
	l := "    " + fg(st.Gray[1], "password for "+a.req.User+"  ") +
		fg(st.Gray[3], strings.Repeat("•", len(a.text))) + fg(st.Blink(m.now, a.picked), theme.GlyphCaret)
	switch {
	case a.checking:
		l += fg(st.Gray[1], "  checking…")
	case a.err != "":
		l += fg(st.Color(theme.Error), "  "+theme.GlyphError+" "+a.err)
	}
	return l
}

// hints — подсказки клавиш для того, что сейчас на экране.
func (m model) hints() []theme.KeyHint {
	switch {
	case m.auth != nil:
		return []theme.KeyHint{hint("enter", "confirm"), hint("esc", "cancel")}
	case m.busy:
		return nil
	case m.asking:
		return []theme.KeyHint{hint("enter", "confirm"), hint("esc", "keep")}
	case m.opts != nil && m.opts.inside:
		o := m.opts
		hs := []theme.KeyHint{hint("↑↓", "move")}
		if o.current().param() && !(o.forced && o.current() == fOnError) {
			hs = append(hs, hint("←→", "choose"))
		}
		if o.current() == fWhen {
			hs = append(hs, hint("0-9", "time"))
		}
		if o.current() == fConfirm {
			hs = append(hs, hint("enter", o.action.Name()))
		}
		return append(hs, hint("esc", "clear"), m.quitHint())
	}
	if m.executing() {
		var hs []theme.KeyHint
		if p := m.cancelable(); p != nil {
			do := "cancel"
			if p.Status == power.Failed {
				do = "dismiss"
			}
			hs = append(hs, hint("x", do))
		}
		return append(hs, hint("q", "close"))
	}
	hs := []theme.KeyHint{hint("↑↓", "move"), hint("enter", "select")}
	if m.opts != nil {
		hs = append(hs, hint("esc", "clear"))
	}
	return append(hs, m.quitHint())
}

// quitHint — q: выход, а у принудительного меню — закрыть (и получить
// таймер выхода).
func (m model) quitHint() theme.KeyHint {
	if m.forced {
		return hint("q", "close")
	}
	return hint("q", "quit")
}

func hint(key, do string) theme.KeyHint { return theme.KeyHint{Key: key, Do: do} }
