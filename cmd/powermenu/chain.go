package main

import (
	"fmt"
	"image/color"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"magicos/internal/power"
	"magicos/internal/theme"
)

// Верхний блок — строка статуса и цепочка: что произойдёт, по шагам.
//
//	status: waiting for input
//	session ──▶ wait 45m ──▶ update ──▶ poweroff ──│ off
//	session ──▶ logout ┄┄┄ idle 30s ──▶ sleep
//
// Цепочка строится из того, что выбирают сейчас, а если ничего не
// выбирают — из назначенного. Глифов в ней нет: шаг читается по яркости.
// Ярче всех — текущий шаг: идущая сессия белая, любой другой текущий шаг
// спокойно мигает оранжевым. Тусклее — предстоящие, ещё тусклее —
// пройденные и то, чем всё кончается (off, idle, sleep). Шаг, который
// сейчас правят в меню, мигает, как блок цифр на табло в clock.

// stageAt — где шаг относительно текущего момента.
type stageAt int

const (
	past    stageAt = iota // пройден
	current                // идёт сейчас
	ahead                  // предстоит
	result                 // чем всё кончается: off, idle, sleep
)

// linkKind — чем шаг связан с предыдущим.
type linkKind int

const (
	arrow  linkKind = iota // ──▶ потом
	stop                   // ──│ дальше ничего: компьютер выключен
	dashed                 // ┄┄┄ только если никто не войдёт: к idle
)

// ArrowImage — номер первой картинки наконечника стрелки в терминале:
// по картинке на каждый цвет линии (lineColors).
const ArrowImage uint32 = 0x504D01

// lineColors — цвета линий цепочки: обычная, пройденная (тёмно-зелёная) и
// следующая (оранжевая, мигает в такт текущему шагу: горит или погашена
// до тёмного). У каждого — своя картинка наконечника.
func lineColors(st theme.Styles) []color.Color {
	return []color.Color{st.Gray[0], st.Shade(st.Active), st.Progress, st.Shade(st.Progress)}
}

// lineAt — какая линия ведёт к шагу i цепочки s.
type lineAt int

const (
	lineAhead lineAt = iota // ещё не пройдена
	lineDone                // пройдена
	lineNext                // следующая: от текущего шага
)

// lineOf — линия к шагу i. Пройденные и следующая — только когда
// назначенное выполняется (сессия уже пройдена).
func lineOf(s []stage, i int) lineAt {
	switch {
	case s[0].at != past:
		return lineAhead
	case s[i].at == past || s[i].at == current:
		return lineDone
	case s[i-1].at == current && !s[i-1].failed:
		return lineNext
	}
	return lineAhead
}

// lineColor — цвет линии вида l.
func (m model) lineColor(l lineAt) color.Color {
	switch l {
	case lineDone:
		return m.st.Shade(m.st.Active)
	case lineNext:
		return m.st.SlowBlink(m.now, m.st.Progress)
	}
	return m.st.Gray[0]
}

// link — связь вида k цветом c; все одной ширины, чтобы цепочка не
// прыгала. В kitty наконечник стрелки — картинка (theme.ArrowHead), когда
// она уже передана терминалу; до того и в других терминалах — знак.
func (m model) link(k linkKind, c color.Color) string {
	line := lipgloss.NewStyle().Foreground(c)
	switch k {
	case stop:
		return line.Render(" ──" + theme.GlyphStop + " ")
	case dashed:
		return line.Render(" ┄┄┄ ")
	}
	if id, ok := m.arrowImage(c); ok {
		return line.Render(" ──") + theme.PlaceholderRow(id, 0, 1) + " "
	}
	return line.Render(" ──" + theme.GlyphArrow + " ")
}

// arrowImage — номер картинки наконечника цвета c (вправо); false —
// картинок нет или такого цвета нет.
func (m model) arrowImage(c color.Color) (uint32, bool) {
	if m.arrowKey == "" {
		return 0, false
	}
	for i, lc := range lineColors(m.st) {
		if sameColor(lc, c) {
			return ArrowImage + uint32(i), true
		}
	}
	return 0, false
}

func sameColor(a, b color.Color) bool {
	ar, ag, ab, aa := a.RGBA()
	br, bg, bb, ba := b.RGBA()
	return ar == br && ag == bg && ab == bb && aa == ba
}

// syncArrow — передать терминалу картинки наконечника, если их ещё нет
// или поменялись размер клетки (масштаб шрифта) или цвета (фон терминала).
// nil — передавать нечего.
func (m *model) syncArrow() tea.Cmd {
	if !m.graphics {
		return nil
	}
	cw, ch := theme.CellSize()
	if cw == 0 || ch == 0 {
		cw, ch = 10, 20 // терминал не сообщил: картинка всё равно растянется на клетку
	}
	cs := lineColors(m.st)
	key := fmt.Sprint(cw, ch, cs)
	if key == m.arrowKey {
		return nil
	}
	m.arrowKey = key
	var b strings.Builder
	for i, c := range cs {
		b.WriteString(theme.ImageVirtual(ArrowImage+uint32(i), 1, 1, theme.ArrowHead(cw, ch, c)))
	}
	return tea.Raw(b.String())
}

// forgetArrows — убрать картинки наконечника из терминала.
func forgetArrows(st theme.Styles) string {
	var b strings.Builder
	for i := range lineColors(st) {
		b.WriteString(theme.DeleteImage(ArrowImage + uint32(i)))
	}
	return b.String()
}

// stage — шаг цепочки.
type stage struct {
	label  string
	at     stageAt
	link   linkKind
	failed bool    // шаг не удался (обновление)
	hover  bool    // действие под курсором, пока ничего не выбрано
	edits  []field // строки меню, которые правят этот шаг
}

// chain — цепочка для того, что сейчас на экране.
func (m model) chain() []stage {
	if o := m.opts; o != nil {
		return o.chain(m.autosleep)
	}
	if m.executing() {
		return pendingChain(*m.shown(), m.now, m.autosleep)
	}
	// Действие ещё не выбрано: после session — то, на котором курсор,
	// мигает, как поле ввода.
	return []stage{{label: "session", at: current}, {label: m.actions()[m.cursor].Name(), at: ahead, hover: true}}
}

// executing — экран выполнения: что-то назначено, и нового не выбирают.
func (m model) executing() bool { return m.opts == nil && m.shown() != nil }

// choosing — выбирают действие: ещё ничего не выбрано.
func (m model) choosing() bool { return m.opts == nil && !m.executing() }

// shown — назначенное действие, которое показывает верхний блок; nil — нет.
func (m model) shown() *power.Pending {
	if len(m.pending) == 0 {
		return nil
	}
	return &m.pending[0]
}

// chain — цепочка выбираемого в меню. autosleep — положение автосна в
// системе (для перезагрузки: у неё своей строки автосна нет).
func (o options) chain(autosleep power.Autosleep) []stage {
	s := []stage{{label: "session", at: current}}
	switch d := o.delay(); d.Mode {
	case power.In:
		s = append(s, stage{label: "wait " + span(d.In), at: ahead, edits: []field{fWhen}})
	case power.At:
		s = append(s, stage{label: fmt.Sprintf("wait until %02d:%02d", d.At/60, d.At%60), at: ahead, edits: []field{fWhen}})
	}
	if o.action.CanUpdate() && o.update {
		s = append(s, stage{label: "update", at: ahead, edits: []field{fUpdate, fOnError}})
	}
	s = append(s, stage{label: o.action.Name(), at: ahead})
	sleeps := o.action == power.Logout && o.autosleep != power.AutosleepOff ||
		o.action == power.Reboot && autosleep == power.AutosleepAlways
	return append(s, ending(o.action, sleeps)...)
}

// pendingChain — цепочка назначенного действия p в момент now. Срок
// таймера после назначения известен только как момент срабатывания,
// поэтому ожидание — «сколько осталось».
func pendingChain(p power.Pending, now time.Time, autosleep power.Autosleep) []stage {
	s := []stage{{label: "session", at: past}}
	act := ahead
	switch p.Status {
	case power.Waiting:
		left := p.When.Sub(now)
		left = (left + time.Minute - 1).Truncate(time.Minute) // 44:12 — это ещё 45m
		s = append(s, stage{label: "wait " + span(left), at: current})
	case power.Running:
		if !p.Update {
			act = current
		}
	}
	if p.Update {
		u := stage{label: "update", at: ahead}
		switch p.Status {
		case power.Running:
			u.at = current
		case power.Failed:
			u.at, u.failed = current, true
		}
		s = append(s, u)
	}
	s = append(s, stage{label: p.Action.Name(), at: act})
	sleeps := p.Action == power.Logout && autosleep != power.AutosleepOff ||
		p.Action == power.Reboot && autosleep == power.AutosleepAlways
	return append(s, ending(p.Action, sleeps)...)
}

// ending — чем кончается действие a: выключение — off; sleeps — потом
// автосон, если никто не войдёт.
func ending(a power.Action, sleeps bool) []stage {
	switch {
	case a == power.Poweroff:
		return []stage{{label: "off", at: result, link: stop}}
	case sleeps:
		return []stage{
			{label: "idle " + span(power.AutosleepAfter), at: result, link: dashed, edits: []field{fAutosleep}},
			{label: "sleep", at: result, link: arrow, edits: []field{fAutosleep}}, // после простоя — наверняка
		}
	}
	return nil
}

// span — срок коротко: 30s, 45m, 1h 30m, 2h.
func span(d time.Duration) string {
	d = max(d, 0)
	if d < time.Minute {
		return fmt.Sprintf("%ds", int(d/time.Second))
	}
	h, m := int(d/time.Hour), int(d%time.Hour/time.Minute)
	switch {
	case h == 0:
		return fmt.Sprintf("%dm", m)
	case m == 0:
		return fmt.Sprintf("%dh", h)
	}
	return fmt.Sprintf("%dh %dm", h, m)
}

// chainLine — цепочка одной строкой, без отступа. Перед session —
// зелёный кружок: сессия идёт (пройдена — тёмно-зелёный, как её имя).
func (m model) chainLine() string {
	var b strings.Builder
	s := m.chain()
	for i, sg := range s {
		if i > 0 {
			b.WriteString(m.link(sg.link, m.lineColor(lineOf(s, i))))
		}
		b.WriteString(m.stageText(sg, i == 0))
	}
	return strings.TrimRight(b.String(), " ")
}

// stageText — имя шага его цветом; у session — с кружком впереди.
func (m model) stageText(sg stage, session bool) string {
	t := lipgloss.NewStyle().Foreground(m.stageColor(sg, session)).Render(sg.label)
	if !session {
		return t
	}
	c := m.st.Active
	if sg.at == past {
		c = m.st.Shade(m.st.Active)
	}
	return lipgloss.NewStyle().Foreground(c).Render(theme.GlyphActive) + " " + t
}

// stageColor — цвет шага s; session — это сессия (первый шаг).
func (m model) stageColor(s stage, session bool) color.Color {
	st := m.st // без Pulse: оранжевый мигает спокойно, сам по себе
	if o := m.opts; o != nil && o.inside && slices.Contains(s.edits, o.current()) {
		return st.Blink(m.now, o.picked)
	}
	if s.hover {
		return st.Blink(m.now, m.moved)
	}
	switch {
	case s.at == past:
		return st.Shade(st.Active)
	case s.at == current && s.failed:
		return st.Color(theme.Error)
	case s.at == current && session:
		return st.Gray[3]
	case s.at == current:
		return st.SlowBlink(m.now, st.Progress)
	case s.at == ahead:
		return st.Gray[2]
	}
	return st.Gray[0]
}

// Верхний блок:
//
//	powermenu · <машина>
//	status:   waiting for input          ← полоса с фоном состояния 6%
//	uptime:   13h 55m
//	updates:  40 packages · incl. linux
//	──────────────────────────────
//	● session ──▶ poweroff ──│ off
//	──────────────────────────────

// readings — колонка значений показаний.
const readings = 12

// reading — строка показания: подпись серым, значение.
func reading(st theme.Styles, name, value string) string {
	return "  " + st.Header.Render(name+strings.Repeat(" ", readings-2-len(name))) + value
}

// statusLine — строка статуса полосой во всю ширину w (0 — без полосы до
// края): фон — 6% цвета состояния. Подпись белая, за ней — ждём выбора
// (серым), выполняется назначенное (оранжевым, мигает в такт текущему
// шагу) или оно не удалось (коралловым).
func (m model) statusLine(w int) string {
	state, text, c := theme.Inactive, "waiting for input", m.st.Gray[2]
	if m.forced { // принудительное меню открыл sleep-saver: пора спать
		state, text, c = theme.Seen, "bed time", m.st.Color(theme.Seen)
	}
	if p := m.shown(); m.executing() {
		state, text, c = theme.Progress, "execution", m.st.SlowBlink(m.now, m.st.Progress)
		if p.Status == power.Failed {
			state, text, c = theme.Error, "failed", m.st.Color(theme.Error)
		}
	}
	bg := m.st.Tint[state]
	on := func(c color.Color) lipgloss.Style { return lipgloss.NewStyle().Foreground(c).Background(bg) }
	l := on(nil).Render("  ") + on(m.st.Gray[3]).Render("status:"+strings.Repeat(" ", readings-2-len("status:"))) +
		on(c).Render(text)
	return l + on(nil).Render(strings.Repeat(" ", max(w-lipgloss.Width(l), 0)))
}

// uptimeLine — сколько система работает.
func (m model) uptimeLine(st theme.Styles) string {
	v := st.Dim.Render("—")
	if !m.boot.IsZero() {
		v = st.Selected.Render(longSpan(m.now.Sub(m.boot)))
	}
	return reading(st, "uptime:", v)
}

// longSpan — долгий срок: 13h 55m, 2d 4h.
func longSpan(d time.Duration) string {
	d = d.Truncate(time.Minute)
	if d >= 24*time.Hour {
		days, h := int(d/(24*time.Hour)), int(d%(24*time.Hour)/time.Hour)
		return fmt.Sprintf("%dd %dh", days, h)
	}
	return span(d)
}

// updatesLine — сколько пакетов ждут обновления и есть ли среди них ядра.
// Пока идёт (или упало) обновление, число — из списка самого pacman:
// checkupdates в это время видит уже обновлённое и показал бы меньше.
func (m model) updatesLine(st theme.Styles) string {
	u, uerr := m.updates, m.updatesErr
	if p := m.shown(); m.executing() && p.Update && p.Status != power.Waiting {
		if pr := power.ParseProgress(m.log); pr.Packages > 0 {
			pu := pr.Updates(m.kernels)
			u, uerr = &pu, ""
		}
	}
	var v string
	switch {
	case uerr != "":
		v = lipgloss.NewStyle().Foreground(st.Color(theme.Error)).Render(theme.GlyphError + " " + uerr)
	case u == nil:
		v = st.Header.Render("checking…")
	case u.Count == 0:
		v = st.Selected.Render("none")
	default:
		n := fmt.Sprintf("%d packages", u.Count)
		if u.Count == 1 {
			n = "1 package"
		}
		v = st.Selected.Render(n)
		if len(u.Kernels) > 0 {
			v += st.Header.Render(" · incl. ") + st.Selected.Render(strings.Join(u.Kernels, ", "))
		}
	}
	return reading(st, "updates:", v)
}

// topLines — верхний блок шириной w (для полосы статуса и линии над
// цепочкой; линия под ней — та, что отделяет список). В окне (--window)
// имени утилиты нет: оно в рамке.
func (m model) topLines(st theme.Styles, w int) []string {
	var out []string
	if !m.window {
		t := "  " + st.Selected.Render("powermenu")
		if m.host != "" {
			t += st.Header.Render(" · " + m.host)
		}
		out = append(out, t)
	}
	out = append(out, m.statusLine(w), m.uptimeLine(st), m.updatesLine(st))
	return append(out, sepLine(st, w), "  "+m.chainLine())
}

// sepLine — линия между блоками длиной w.
func sepLine(st theme.Styles, w int) string { return "  " + st.FrameLine(w-2) }

// widest — ширина самой широкой строки.
func widest(lines ...[]string) int {
	n := 0
	for _, ls := range lines {
		for _, l := range ls {
			n = max(n, lipgloss.Width(l))
		}
	}
	return n
}
