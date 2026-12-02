package main

import (
	"image/color"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/godbus/dbus/v5"

	"magicos/internal/theme"
)

// Вкладка vpn — подключения WireGuard (vpn.go — как они живут в системе).
//
//	nl-124        ● on              boot  198.51.100.7:51820
//	us-free       ○ off                   203.0.113.9:51820
//
// Enter — включить или выключить (включённым может быть только одно;
// включённое поднимется и после перезагрузки — пометка boot),
// X — удалить (вопрос «delete?», Enter), A — добавить (vpnadd.go),
// R — перечитать список.

// vpnData — состояние вкладки.
type vpnData struct {
	loaded  bool
	err     string             // список не прочитать — почему (в линии с вкладками)
	confs   []vpnConf          // подключения MagicOS по имени
	states  map[string]vpnUnit // имя → служба: ActiveState и автозапуск
	op      map[string]string  // что сейчас делаем: имя → start, stop, delete
	errs    map[string]string  // ошибка в строке
	ask     string             // строка с вопросом «delete?»
	add     *vpnAdd            // добавление; nil — не добавляем
	auth    *authField         // пароль системы для добавления или удаления
	authFor string             // кому он нужен: имя (удаление) или authForAdd
	ticking bool               // идёт отсчёт перечитывания состояний
}

// authForAdd — пароль системы нужен добавлению (не имя: в имени нет \x00).
const authForAdd = "\x00add"

func newVPNData() vpnData {
	return vpnData{states: map[string]vpnUnit{}, op: map[string]string{}, errs: map[string]string{}}
}

type (
	vpnListMsg struct {
		confs []vpnConf
		err   error
	}
	vpnStatesMsg struct {
		states map[string]vpnUnit
		tick   bool // из отсчёта: после него — следующий
	}
	vpnTickMsg struct{}
	// vpnOpMsg — включение, выключение или удаление закончилось. states —
	// состояния служб, прочитанные сразу после действия (nil — не читали):
	// пометка действия и новое состояние меняются разом, без промежутка,
	// где подключение выглядит выключенным.
	vpnOpMsg struct {
		name, op string
		err      error
		states   map[string]vpnUnit
	}
	// vpnAddedMsg — добавление закончилось.
	vpnAddedMsg struct {
		name string
		err  error
	}
)

// vpnKey — подключение как строка списка: за неё держится курсор.
func vpnKey(name string) dbus.ObjectPath { return dbus.ObjectPath("vpn:" + name) }

// vpnRow — строка вкладки vpn.
type vpnRow struct {
	name, endpoint string
	state          string // ActiveState службы; "" — неизвестно
	boot           bool   // поднимается при загрузке
	op             string // что сейчас делаем
	err            string
	ask            bool
}

func (v vpnData) rows() []vpnRow {
	rows := make([]vpnRow, len(v.confs))
	for i, c := range v.confs {
		u := v.states[c.name]
		rows[i] = vpnRow{name: c.name, endpoint: c.endpoint, state: u.state, boot: u.boot, op: v.op[c.name],
			err: v.errs[c.name], ask: v.ask == c.name}
	}
	return rows
}

// current — подключение для верхнего блока: то, что включается или
// выключается сейчас, иначе включённое, иначе то, что не включилось.
func (v vpnData) current() (vpnRow, bool) {
	rows := v.rows()
	for _, pick := range []func(r vpnRow) bool{
		func(r vpnRow) bool { return r.op == "start" || r.op == "stop" },
		func(r vpnRow) bool { return up(r.state) || r.state == "deactivating" },
		func(r vpnRow) bool { return r.state == "failed" },
	} {
		for _, r := range rows {
			if pick(r) {
				return r, true
			}
		}
	}
	return vpnRow{}, false
}

// names — имена подключений.
func (v vpnData) names() []string {
	n := make([]string, len(v.confs))
	for i, c := range v.confs {
		n[i] = c.name
	}
	return n
}

// busy — идёт ли действие, после которого состояние ещё не устоялось.
func (v vpnData) busy() bool {
	if len(v.op) > 0 {
		return true
	}
	for _, u := range v.states {
		if s := u.state; s == "activating" || s == "deactivating" {
			return true
		}
	}
	return false
}

// vpnLoad — перечитать список подключений.
func (m model) vpnLoad() tea.Cmd {
	w := m.w
	return func() tea.Msg { c, err := w.vpnList(); return vpnListMsg{c, err} }
}

// vpnRefresh — перечитать состояния служб.
func (m model) vpnRefresh(tick bool) tea.Cmd {
	w, names := m.w, m.vpn.names()
	return func() tea.Msg { return vpnStatesMsg{w.vpnStates(names), tick} }
}

// vpnUpdate — сообщения вкладки vpn; ok — сообщение было её.
func (m model) vpnUpdate(msg tea.Msg) (model, tea.Cmd, bool) {
	v := &m.vpn
	switch msg := msg.(type) {
	case vpnListMsg:
		v.loaded, v.err = true, ""
		if msg.err != nil {
			v.err = "vpn: " + vpnDescribe(msg.err)
			return m, nil, true
		}
		v.confs = msg.confs
		m.follow()
		cmd := m.vpnRefresh(false)
		if !v.ticking {
			v.ticking = true
			cmd = m.vpnRefresh(true)
		}
		return m, cmd, true

	case vpnStatesMsg:
		v.states = msg.states
		if !msg.tick {
			return m, nil, true
		}
		return m, tea.Tick(VPNEvery, func(time.Time) tea.Msg { return vpnTickMsg{} }), true

	case vpnTickMsg:
		return m, m.vpnRefresh(true), true

	case vpnOpMsg:
		delete(v.op, msg.name)
		if msg.states != nil {
			v.states = msg.states
		}
		if v.authFor == msg.name {
			v.dropAuth()
			v.authFor = ""
		}
		if msg.err != nil {
			v.errs[msg.name] = vpnDescribe(msg.err)
		}
		if msg.op == "delete" && msg.err == nil {
			return m, m.vpnLoad(), true
		}
		return m, m.vpnRefresh(false), true

	case vpnAddedMsg:
		a := v.add
		if v.authFor == authForAdd {
			v.dropAuth()
			v.authFor = ""
		}
		if a == nil {
			return m, nil, true
		}
		a.saving = false
		if msg.err != nil {
			a.err = vpnDescribe(msg.err)
			return m, nil, true
		}
		a.wipe()
		v.add = nil
		m.cursor, m.sel = 0, vpnKey(msg.name) // курсор — на новое подключение
		return m, m.vpnLoad(), true
	}
	return m, nil, false
}

// dropAuth закрывает поле пароля системы; если пароль ещё не отправили —
// отказ polkit (помощник ответит «canceled»).
func (v *vpnData) dropAuth() {
	a := v.auth
	if a == nil {
		return
	}
	a.wipe()
	if !a.checking {
		go func() { a.req.Reply <- nil }()
	}
	v.auth = nil
}

// vpnAt — подключение под курсором.
func (m model) vpnAt() (vpnRow, bool) {
	if r := m.vpn.rows(); m.tab == tabVPN && m.cursor >= 0 && m.cursor < len(r) {
		return r[m.cursor], true
	}
	return vpnRow{}, false
}

// vpnEnter — Enter на подключении: включённое — выключить, иначе —
// включить, выключив остальные. Пока идёт одно действие, другое не
// начинается: включённым может быть только одно.
func (m model) vpnEnter() (tea.Model, tea.Cmd) {
	r, ok := m.vpnAt()
	if !ok || len(m.vpn.op) > 0 {
		return m, nil
	}
	delete(m.vpn.errs, r.name)
	w, name, names := m.w, r.name, m.vpn.names()
	if up(r.state) {
		m.vpn.op[name] = "stop"
		return m, func() tea.Msg { err := w.vpnStop(name); return vpnOpMsg{name, "stop", err, w.vpnStates(names)} }
	}
	var others []string
	for _, n := range m.vpn.names() {
		if n != name {
			others = append(others, n)
		}
	}
	m.vpn.op[name] = "start"
	return m, func() tea.Msg {
		err := w.vpnStart(name, others)
		return vpnOpMsg{name, "start", err, w.vpnStates(names)}
	}
}

// vpnAskDelete — X: вопрос «delete?» у строки.
func (m model) vpnAskDelete() (tea.Model, tea.Cmd) {
	if r, ok := m.vpnAt(); ok && r.op == "" {
		delete(m.vpn.errs, r.name)
		m.vpn.ask = r.name
	}
	return m, nil
}

// vpnAskKey — клавиша, пока у строки «delete?» (CLAUDE.md): Enter
// подтверждает, X ещё раз ничего не меняет, любая другая снимает вопрос.
func (m model) vpnAskKey(k string) (tea.Model, tea.Cmd) {
	name := m.vpn.ask
	switch k {
	case "x":
		return m, nil
	case "enter":
		m.vpn.ask = ""
		if len(m.vpn.op) > 0 {
			return m, nil
		}
		w := m.w
		m.vpn.op[name], m.vpn.authFor = "delete", name
		return m, func() tea.Msg { return vpnOpMsg{name, "delete", w.vpnDelete(name), nil} }
	}
	m.vpn.ask = ""
	return m, nil
}

// vpnHints — подсказки клавиш вкладки vpn (курсор в списке).
func (m model) vpnHints() []theme.KeyHint {
	quit, tabs := theme.KeyHint{Key: "q", Do: "quit"}, theme.KeyHint{Key: "←→", Do: "tabs"}
	if a := m.vpn.add; a != nil {
		return a.hints()
	}
	if m.vpn.ask != "" {
		return []theme.KeyHint{{Key: "enter", Do: "delete"}, {Key: "esc", Do: "cancel"}}
	}
	var h []theme.KeyHint
	if r, ok := m.vpnAt(); ok && r.op == "" {
		do := "turn on"
		if up(r.state) {
			do = "turn off"
		}
		h = append(h, theme.KeyHint{Key: "enter", Do: do}, theme.KeyHint{Key: "x", Do: "delete"})
	}
	return append(h, theme.KeyHint{Key: "a", Do: "add"}, theme.KeyHint{Key: "r", Do: "reload"}, tabs, quit)
}

// vpnLook — как показать состояние подключения: цвет, глиф, слово.
func vpnLook(r vpnRow) (theme.State, string, string) {
	switch {
	case r.op == "delete":
		return theme.Progress, theme.GlyphInactive, "deleting…"
	case r.op == "start", r.op == "" && r.state == "activating":
		return theme.Progress, theme.GlyphInactive, "connecting…"
	case r.op == "stop", r.state == "deactivating":
		return theme.Progress, theme.GlyphInactive, "disconnecting…"
	case r.state == "active", r.state == "reloading":
		return theme.Active, theme.GlyphActive, "on"
	case r.state == "failed":
		return theme.Error, theme.GlyphError, "failed"
	}
	return theme.Inactive, theme.GlyphInactive, "off"
}

// vpnWordW — ширина слова состояния («disconnecting…»).
const vpnWordW = 14

// vpnLines — строки вкладки vpn шириной w.
func vpnLines(st theme.Styles, in listInput, w int) []string {
	v := in.vpn
	if v.add != nil {
		return addLines(st, v.add, v.auth, w, in.now)
	}
	dim := func(t string) []string { return []string{line(st, []seg{{t: "  " + t, c: st.Gray[1]}}, w, false, nil)} }
	rows := v.rows()
	switch {
	case !v.loaded:
		return dim("—")
	case len(rows) == 0:
		return dim("no vpn connections · a to add")
	}
	nameW := 0
	for _, r := range rows {
		nameW = max(nameW, min(lipgloss.Width(r.name), nameMax))
	}
	var out []string
	for i := in.offset; i < min(len(rows), in.offset+in.visible); i++ {
		r := rows[i]
		out = append(out, vpnLine(st, r, nameW, w, i == in.cursor))
		if v.auth != nil && v.authFor == r.name {
			out = append(out, authLine(st, v.auth, w, in.now))
		}
	}
	return out
}

// vpnLine — строка подключения. Фон — по состоянию: включено — зелёный,
// включается и выключается — оранжевый (мигает), сбой — коралловый.
func vpnLine(st theme.Styles, r vpnRow, nameW, w int, sel bool) string {
	state, glyph, word := vpnLook(r)
	var bg color.Color
	if state != theme.Inactive {
		bg = st.Tint[state]
	}
	boot := "      "
	if r.boot {
		boot = "boot  " // поднимется при загрузке
	}
	name := ansi.Truncate(r.name, nameW, "…")
	segs := []seg{
		{t: " " + name + strings.Repeat(" ", nameW-lipgloss.Width(name)) + "  ", c: st.Gray[3]},
		{t: glyph, c: st.Color(state), glyph: true},
		{t: " " + word + strings.Repeat(" ", max(vpnWordW-lipgloss.Width(word), 0)) + "  ", c: st.Gray[1]},
		{t: boot, c: st.Gray[1]},
		{t: r.endpoint, c: st.Gray[1]},
	}
	switch {
	case r.ask:
		segs = append(segs, seg{t: "  "}, seg{t: " delete? ", c: st.Color(theme.Error), bg: st.Tint[theme.Error], glyph: true})
	case r.err != "":
		segs = append(segs, seg{t: "  " + theme.GlyphError + " " + r.err, c: st.Color(theme.Error)})
	}
	return line(st, segs, w, sel, bg)
}

// vpnAnimating — нужен ли таймер мигания: что-то включается или
// выключается, или идёт ввод.
func (v vpnData) animating() bool {
	return v.busy() || v.auth != nil || v.add != nil && v.add.stage != addPick && !v.add.saving
}

// vpnWipe затирает всё введённое (при выходе).
func (v *vpnData) wipe() {
	if v.add != nil {
		v.add.wipe()
	}
	v.dropAuth()
}
