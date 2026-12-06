package main

import (
	"fmt"
	"image/color"
	"math"
	"strconv"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"magicos/internal/theme"
)

// Окно (--window) — по макету:
//
//	┌─ ¹output ─ ²input ─ ³apps ─ ⁴card ─────────────────────────┬──────────────────────┐
//	│                                                            │                      │
//	│  sound          muted │ on                                 │ 150─▁▁    62 %       │
//	│  state:         ◉ playing · 3 streams                      │    ─██  −12.4 dB     │
//	│  …                                                         │ 100─██               │
//	├─ devices ──────────────────────────────────────────────────┤  …    ▆▆ ▆▆ 0        │
//	│   name                 port       format     volume  state │       ▆▆ ▆▆ -6       │
//	│ ◉ Realtek ALC897       speakers   48 kHz…      62 %  default│       …              │
//	└───── enter set default · m mute · +− volume · … ───────────┴──────────────────────┘
//
// Сверху — то, что под курсором в списке (или по умолчанию), снизу —
// список; справа — шкала громкости и индикатор уровня L/R (dBFS). У apps и
// card правой колонки нет: список во всю ширину.

// Размер окна в знаках: его задаёт служба magicos-volume (TestWindowFits).
const (
	WindowCols = 124
	WindowRows = 24
)

// WindowUnit — служба systemd пользователя с окном: через неё окно одно.
const WindowUnit = "magicos-volume.service"

// AppID — app_id окна в sway (kitty --class): по нему sway ставит окно.
const AppID = "magicos-volume"

const (
	rightW  = 24 // правая колонка: шкала и индикатор
	keyW    = 16 // колонка подписей сверху («state:»)
	topRows = 7  // строк сверху
	listTop = 9  // строка с линией вкладок списка
)

// windowView — окно целиком.
func (m model) windowView() string {
	st := m.st
	w, h := m.width, m.height
	if w <= 0 || h <= 0 {
		w, h = WindowCols, WindowRows
	}
	iw, ih := w-2, max(h-2, 0)
	right := m.deviceTab()
	lw := iw
	if right {
		lw = iw - 1 - rightW
	}

	hints := m.hints()
	bottom, fits := bottomHints(st, hints, iw) // по всей нижней линии, как в макете
	var left []string
	if m.help && !fits {
		left = []string{""}
		for _, g := range st.HintGrid(hints, lw-4) {
			left = append(left, "  "+g)
		}
	} else {
		left = m.leftColumn(lw, ih)
	}
	var rc []string
	if right {
		d, _ := m.shownDevice()
		rc = m.rightColumn(d, ih)
	}
	rows := make([]string, ih)
	for i := range rows {
		l := ""
		if i < len(left) {
			l = left[i]
		}
		r := padTo(l, lw)
		if right {
			sep := "│"
			if i == listTop && !(m.help && !fits) {
				sep = "┤"
			}
			r += fg(st.Line).Render(sep) + rc[i]
		}
		rows[i] = r
	}

	tabs := []theme.Tab{
		{Key: theme.Superscript(1), Name: "output"},
		{Key: theme.Superscript(2), Name: "input"},
		{Key: theme.Superscript(3), Name: "apps"},
		{Key: theme.Superscript(4), Name: "card"},
	}
	top := st.Tabs(tabs, int(m.tab), lw)
	if right {
		top += fg(st.Line).Render("┬") + st.FrameLine(rightW)
	}
	bot := st.FrameLabel(iw, bottom)
	if right {
		bot = st.FrameLabelJoint(iw, bottom, lw) // стык с колонкой, если подсказки его не закрывают
	}
	return st.Panel(w, top, rows, bot)
}

// leftColumn — левая часть окна: сверху — о выбранном, ниже — список.
func (m model) leftColumn(lw, ih int) []string {
	st := m.st
	out := []string{""}
	switch m.tab {
	case tabApps:
		out = append(out, m.streamTop(lw)...)
	case tabCard:
		out = append(out, m.cardTop(lw)...)
	default:
		out = append(out, m.deviceTop(lw)...)
	}
	for len(out) < listTop {
		out = append(out, "")
	}

	// Линия вкладок списка: стыкуется с рамкой слева (и с колонкой справа).
	var subs []theme.Tab
	switch m.tab {
	case tabApps:
		subs = []theme.Tab{{Name: "playback " + strconv.Itoa(len(m.snap.playback))},
			{Name: "recording " + strconv.Itoa(len(m.snap.record))}}
		if len(summary(m.snap.record)) > 0 {
			subs[1].State = theme.Busy // кто-то пишет — видно и с вкладки playback
		}
	case tabCard:
		c, _ := m.shownCard()
		subs = []theme.Tab{{Name: "cards " + strconv.Itoa(len(m.snap.cards))},
			{Name: "profiles " + strconv.Itoa(len(c.profiles))}}
	default:
		subs = []theme.Tab{{Name: "devices"}}
	}
	out = append(out, st.Tabs(subs, m.sub[m.tab], lw))

	avail := ih - len(out) - 1 // последняя строка — подвал
	var list []string
	switch {
	case m.tab == tabApps:
		list = m.streamList(lw, avail)
	case m.tab == tabCard && m.sub[tabCard] == subCards:
		list = m.cardList(lw, avail)
	case m.tab == tabCard:
		list = m.profileList(lw, avail)
	default:
		list = m.deviceList(lw, avail)
	}
	out = append(out, list...)
	for len(out) < ih-1 {
		out = append(out, "")
	}
	return append(out[:ih-1], m.footer(lw))
}

// footer — подвал: ошибка или сколько мониторов скрыто.
func (m model) footer(lw int) string {
	st := m.st
	errText := m.actErr
	if errText == "" {
		errText = m.loadErr
	}
	if errText == "" && m.menu != nil && m.menu.kind == menuRestore {
		errText = m.restoreErr
	}
	if errText != "" {
		return line(st, []seg{{t: "  " + theme.GlyphError + " " + errText, c: st.Color(theme.Error)}}, lw, false, nil)
	}
	if m.tab == tabIn && m.sub[tabIn] == subDevices {
		n := m.snap.monitors()
		switch {
		case n > 0 && !m.monitors:
			return line(st, []seg{{t: fmt.Sprintf("  %d monitor sources hidden · v view", n), c: st.Gray[0]}}, lw, false, nil)
		case n > 0:
			return line(st, []seg{{t: "  monitor sources shown · v hide", c: st.Gray[0]}}, lw, false, nil)
		}
	}
	return ""
}

// kv — строка «подпись: значение» сверху.
func kv(st theme.Styles, key, val string, lw int) string {
	return ansi.Truncate("  "+fg(st.Gray[1]).Render(padTo(key, keyW))+val, lw, "…")
}

// band — первая строка сверху: имя на подложке и переключатель звука.
func band(st theme.Styles, name string, muted, has bool, lw int) string {
	bg := st.Tint[theme.Inactive]
	w := keyW
	if !has {
		w = min(max(w, lipgloss.Width(name)), max(lw-2, 0)) // без переключателя имя — во всю длину
	}
	r := lipgloss.NewStyle().Background(bg).Render("  ") +
		lipgloss.NewStyle().Foreground(st.Gray[3]).Background(bg).Bold(true).Render(padTo(name, w))
	if has {
		r += muteSwitch(st, muted, bg)
	}
	return r + lipgloss.NewStyle().Background(bg).Render(strings.Repeat(" ", max(lw-lipgloss.Width(r), 0)))
}

// stateText — «◉ playing» цветом состояния.
func stateText(st theme.Styles, s theme.State, word string) string {
	c := st.Color(s)
	return fg(c).Render(theme.Glyph(s) + " " + word)
}

// volumeText — полоска, проценты и децибелы.
func volumeText(st theme.Styles, vol []uint32, muted bool, w int) string {
	var b strings.Builder
	for _, s := range bar(st, percent(vol), w, muted, false) {
		b.WriteString(fg(s.c).Render(s.t))
	}
	return b.String() + fg(st.Gray[3]).Render(padLeft(pct(percent(vol)), 7)) + fg(st.Gray[1]).Render("  "+decibels(vol))
}

// balanceText — «L ───┃─── R  center»: отметка баланса на линии; пока его
// правят — мигает, как место ввода.
func (m model) balanceText(vol []uint32, chans []string) string {
	st := m.st
	const w = 31
	b := balance(vol, chans)
	at := int(math.Round((b + 1) / 2 * (w - 1)))
	mark, word := st.Gray[3], st.Gray[2]
	if m.balance {
		mark, word = st.Blink(m.now, m.balAt), st.Gray[3]
	}
	var s strings.Builder
	s.WriteString(fg(st.Gray[1]).Render("L "))
	for i := range w {
		if i == at {
			s.WriteString(fg(mark).Render("┃"))
		} else {
			s.WriteString(fg(st.Gray[0]).Render("─"))
		}
	}
	s.WriteString(fg(st.Gray[1]).Render(" R  ") + fg(word).Render(balanceWord(b)))
	return s.String()
}

// deviceTop — о показанном устройстве (вкладки output и input).
func (m model) deviceTop(lw int) []string {
	st := m.st
	out := m.tab == tabOut
	name := "sound"
	if !out {
		name = "mic"
	}
	d, ok := m.shownDevice()
	if !ok {
		return []string{band(st, name, false, false, lw), kv(st, "state:", fg(st.Gray[1]).Render("— no device"), lw)}
	}
	a := m.snap.activity(d)
	var state string
	switch a {
	case actBusy:
		on := m.snap.streamsOn(d)
		note := fmt.Sprintf(" · %d streams", len(on))
		if len(on) == 1 {
			note = " · 1 stream"
		}
		if !out {
			note = " · " + summary(on)
		}
		state = stateText(st, theme.Busy, busyWord(out)) + fg(st.Gray[1]).Render(note)
	case actIdle:
		state = stateText(st, theme.Active, "idle")
	case actUnplugged:
		state = fg(st.Gray[1]).Render(theme.GlyphInactive + " unplugged")
	default:
		state = stateText(st, theme.Inactive, "suspended")
	}
	if m.snap.isDefault(d) {
		state += fg(st.Gray[1]).Render(" · default")
	}

	device := fg(st.Gray[3]).Render(devName(d))
	if k := devKind(d); k != "" {
		device += fg(st.Gray[1]).Render("  " + k)
	}

	port := fg(st.Gray[1]).Render("—")
	if p := portName(d); p != "" {
		port = fg(st.Gray[3]).Render(p)
		var gone []string
		for _, q := range d.ports {
			if q.name != d.port && q.avail == availNo {
				gone = append(gone, strings.ToLower(q.desc)+" unplugged")
			}
		}
		if len(gone) > 0 {
			port += fg(st.Gray[0]).Render("  · " + strings.Join(gone, " · "))
		}
	}

	vol := "volume:"
	if !out {
		vol = "gain:"
	}
	rows := []string{
		band(st, name, d.mute, true, lw),
		kv(st, "state:", state, lw),
		kv(st, "device:", device, lw),
		kv(st, "port:", port, lw),
		kv(st, "format:", m.formatText(d.spec, d.latency), lw),
		kv(st, vol, volumeText(st, d.vol, d.mute, 36), lw),
	}
	switch {
	case out && hasBalance(d.channels):
		rows = append(rows, kv(st, "balance:", m.balanceText(d.vol, d.channels), lw))
	case out:
		rows = append(rows, kv(st, "balance:", fg(st.Gray[1]).Render("— mono"), lw))
	default:
		rows = append(rows, kv(st, "level:", m.levelText(d), lw))
	}
	return rows
}

// formatText — «48 kHz · 16 bit · 2 ch · 21.3 ms»: частота ярче.
func (m model) formatText(spec string, latency float64) string {
	st := m.st
	f := format(spec)
	if f == "" {
		return fg(st.Gray[1]).Render("—")
	}
	first, rest, _ := strings.Cut(f, " · ")
	s := fg(st.Gray[3]).Render(first)
	if rest != "" {
		s += fg(st.Gray[1]).Render(" · " + rest)
	}
	if latency > 0 {
		s += fg(st.Gray[1]).Render(" · " + strconv.FormatFloat(latency/1000, 'f', 1, 64) + " ms")
	}
	return s
}

// levelText — уровень входа строкой: полоска по dBFS, выключенный — «—».
func (m model) levelText(d device) string {
	st := m.st
	switch {
	case d.mute:
		return fg(st.Gray[1]).Render("—  ") + fg(st.Color(theme.Off)).Render(theme.GlyphOff+" muted") +
			fg(st.Gray[1]).Render(", apps receive silence")
	case m.mtr == nil:
		return fg(st.Gray[1]).Render("—")
	}
	const w = 36
	db := max(m.lvl.db[0], m.lvl.db[1])
	lit := int(math.Round(deflection(db) * w))
	var b strings.Builder
	for i := range w {
		c := meterColor(st, segDB(float64(i)+0.5, w))
		if i >= lit {
			c = st.MeterOff
		}
		b.WriteString(fg(c).Render(theme.GlyphMeter))
	}
	return b.String() + fg(st.Gray[3]).Render(padLeft(strconv.Itoa(int(math.Round(db))), 7)) + fg(st.Gray[1]).Render(" dBFS")
}

// streamTop — о потоке под курсором (вкладка apps).
func (m model) streamTop(lw int) []string {
	st := m.st
	s, ok := m.shownStream()
	if !ok {
		word := "no apps playing"
		if m.sub[tabApps] == subRecording {
			word = "no apps recording"
		}
		return []string{band(st, "apps", false, false, lw), kv(st, "state:", fg(st.Gray[1]).Render("○ "+word), lw),
			"", "", "", "", kv(st, "restore:", m.restoreText(), lw)}
	}
	state := stateText(st, streamState(s), streamWord(s))
	if pid := s.props["application.process.id"]; pid != "" {
		state += fg(st.Gray[1]).Render(" · pid " + pid)
	}
	med := fg(st.Gray[1]).Render("—")
	if t := media(s); t != "" {
		med = fg(st.Gray[3]).Render(t)
	}
	devKey := "output:"
	if !s.out {
		devKey = "input:"
	}
	dev := fg(st.Gray[1]).Render("—")
	if d, ok := m.snap.deviceAt(s.out, s.dev); ok {
		dev = fg(st.Gray[3]).Render(fullName(d))
		if m.snap.pinnedStream(s) {
			dev += fg(st.Gray[1]).Render("  pinned")
		} else {
			dev += fg(st.Gray[1]).Render("  follows default")
		}
	}
	vol := volumeText(st, s.vol, s.mute, 36)
	if b := balance(s.vol, s.channels); b != 0 && hasBalance(s.channels) {
		vol += fg(st.Gray[1]).Render("  · " + balanceWord(b))
	}
	volKey := "volume:"
	if m.balance {
		volKey, vol = "balance:", m.balanceText(s.vol, s.channels)
	}
	return []string{
		band(st, appName(s), s.mute, true, lw),
		kv(st, "state:", state, lw),
		kv(st, "media:", med, lw),
		kv(st, devKey, dev, lw),
		kv(st, "format:", m.formatText(s.spec, 0), lw),
		kv(st, volKey, vol, lw),
		kv(st, "restore:", m.restoreText(), lw),
	}
}

// cardTop — о карте под курсором (вкладка card): включена ли, что за
// устройство, драйвер, профиль и какие выходы и входы он даёт.
func (m model) cardTop(lw int) []string {
	st := m.st
	c, ok := m.shownCard()
	if !ok {
		return []string{band(st, "card", false, false, lw), kv(st, "state:", fg(st.Gray[1]).Render("— no cards"), lw)}
	}
	p := c.activeProfile()
	state := stateText(st, theme.Inactive, "off")
	if c.active != "off" {
		state = stateText(st, theme.Active, "on") + fg(st.Gray[1]).Render(" · "+countWord(p.sinks, "output")+
			" · "+countWord(p.sources, "input"))
	}

	dash := fg(st.Gray[1]).Render("—")
	dev := dash
	if n := c.props["device.product.name"]; n != "" {
		dev = fg(st.Gray[3]).Render(n)
		var more []string
		if v := c.props["device.vendor.name"]; v != "" {
			more = append(more, v)
		}
		if b := c.props["device.bus"]; b != "" {
			more = append(more, b)
		}
		if len(more) > 0 {
			dev += fg(st.Gray[1]).Render("  " + strings.Join(more, " · "))
		}
	}
	driver := dash
	if d := c.props["alsa.driver_name"]; d != "" {
		driver = fg(st.Gray[3]).Render(d)
		if x := c.props["alsa.mixer_name"]; x != "" {
			driver += fg(st.Gray[1]).Render("  " + x)
		}
	}

	unavail := 0
	for _, q := range c.profiles {
		if !q.avail {
			unavail++
		}
	}
	prof := fg(st.Gray[3]).Render(p.desc) + fg(st.Gray[1]).Render(" · "+countWord(len(c.profiles), "profile"))
	if unavail > 0 {
		prof += fg(st.Gray[1]).Render(fmt.Sprintf(" · %d unavailable", unavail))
	}

	names := func(list []device) string {
		var n []string
		for _, d := range list {
			if d.card == c.name {
				n = append(n, fullName(d))
			}
		}
		if len(n) == 0 {
			return dash
		}
		return fg(st.Gray[3]).Render(strings.Join(n, fg(st.Gray[1]).Render(" · ")))
	}
	return []string{
		band(st, c.desc, false, false, lw),
		kv(st, "state:", state, lw),
		kv(st, "device:", dev, lw),
		kv(st, "driver:", driver, lw),
		kv(st, "profile:", prof, lw),
		kv(st, "outputs:", names(m.snap.sinks), lw),
		kv(st, "inputs:", names(m.snap.inputs(false)), lw),
	}
}

// countWord — «1 output», «2 outputs».
func countWord(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return strconv.Itoa(n) + " " + word + "s"
}

// restoreText — помнит ли WirePlumber громкость и выход приложений.
func (m model) restoreText() string {
	st := m.st
	r := m.restore
	switch {
	case !m.restoreOK:
		return fg(st.Gray[1]).Render("—")
	case r.props && r.target:
		return stateText(st, theme.Active, "on") + fg(st.Gray[1]).Render(" · volume and output kept per app")
	case r.props:
		return stateText(st, theme.Active, "volume") + fg(st.Gray[1]).Render(" · output follows default")
	case r.target:
		return stateText(st, theme.Active, "output") + fg(st.Gray[1]).Render(" · volume starts fresh")
	}
	return stateText(st, theme.Inactive, "off") + fg(st.Gray[1]).Render(" · apps start fresh")
}

// ── списки ────────────────────────────────────────────────────────────

// scroll — с какой строки показывать список из n строк в avail строках,
// чтобы строка cur (и меню под ней, extra строк) была видна.
func scroll(n, cur, avail, extra int) int {
	if n <= avail-extra {
		return 0
	}
	return min(max(cur-max(avail-extra-1, 0), 0), max(n-1, 0))
}

// withMenu — строки списка с меню под строкой курсора; видно avail строк.
func (m model) withMenu(rows []string, cur, avail, lw int) []string {
	var box []string
	if m.menu != nil {
		box = menuBox(m.st, m.menuTitle(), m.menuItems(), m.menu.sel, min(lw-6, 72), avail-1)
		for i := range box {
			box[i] = "    " + box[i]
		}
	}
	off := scroll(len(rows), cur, avail, len(box))
	var out []string
	for i := off; i < len(rows) && len(out) < avail; i++ {
		out = append(out, rows[i])
		if i == cur {
			out = append(out, box...)
		}
	}
	return out[:min(len(out), avail)]
}

func dimRow(st theme.Styles, t string, lw int) []string {
	return []string{line(st, []seg{{t: "  " + t, c: st.Gray[1]}}, lw, false, nil)}
}

// deviceList — таблица устройств: name, port, format, volume, state.
func (m model) deviceList(lw, avail int) []string {
	st := m.st
	out := m.tab == tabOut
	devs := m.devices(out)
	portW, fmtW, volW := 16, 16, 7
	nameW := min(max(lw-4-portW-fmtW-volW-3-18, 12), 34)
	volName := "volume"
	if !out {
		volName = "gain"
	}
	head := line(st, []seg{{t: "    " + padTo("name", nameW) + padTo("port", portW) + padTo("format", fmtW) +
		padLeft(volName, volW) + "   state", c: st.Gray[0]}}, lw, false, nil)
	if len(devs) == 0 {
		return append([]string{head}, dimRow(st, "no devices", lw)...)
	}
	cur := m.cur[m.tab][subDevices]
	var rows []string
	for i, d := range devs {
		s := m.snap.devState(d)
		text, sub := st.Gray[3], st.Gray[2]
		if d.unplugged() {
			text, sub = st.Gray[1], st.Gray[0]
		}
		gc := st.Color(s)
		vol := pct(percent(d.vol))
		segs := []seg{
			{t: "  ", c: text},
			{t: theme.Glyph(s), c: gc, glyph: true},
			{t: " " + col(devName(d), nameW), c: text},
			{t: col(portName(d), portW), c: sub},
			{t: col(shortFormat(d.spec), fmtW), c: sub},
			{t: padLeft(vol, volW), c: text},
			{t: "   " + m.snap.stateWord(d), c: sub},
		}
		rows = append(rows, line(st, segs, lw, i == cur, nil))
	}
	return append([]string{head}, m.withMenu(rows, cur, avail-1, lw)...)
}

// cardList — карты и их профили.
func (m model) cardList(lw, avail int) []string {
	st := m.st
	nameW := min(max(lw/3, 16), 40)
	head := line(st, []seg{{t: "    " + padTo("card", nameW) + "profile", c: st.Gray[0]}}, lw, false, nil)
	if len(m.snap.cards) == 0 {
		return append([]string{head}, dimRow(st, "no cards", lw)...)
	}
	cur := m.cur[tabCard][subCards]
	var rows []string
	for i, c := range m.snap.cards {
		s := theme.Active
		if c.active == "off" {
			s = theme.Inactive
		}
		segs := []seg{
			{t: "  "},
			{t: theme.Glyph(s), c: st.Color(s), glyph: true},
			{t: " " + col(c.desc, nameW), c: st.Gray[3]},
			{t: c.activeProfile().desc, c: st.Gray[2]},
			{t: fmt.Sprintf("  · %d profiles", len(c.profiles)), c: st.Gray[0]},
		}
		rows = append(rows, line(st, segs, lw, i == cur, nil))
	}
	return append([]string{head}, m.withMenu(rows, cur, avail-1, lw)...)
}

// profileList — профили карты, выбранной в cards: что включён — зелёный,
// недоступные — тусклые.
func (m model) profileList(lw, avail int) []string {
	st := m.st
	numW, stateW := 9, 13
	nameW := min(max(lw-4-2*numW-stateW, 12), 56)
	head := line(st, []seg{{t: "    " + padTo("profile", nameW) + padLeft("outputs", numW) + padLeft("inputs", numW) +
		"   state", c: st.Gray[0]}}, lw, false, nil)
	c, ok := m.shownCard()
	if !ok {
		return append([]string{head}, dimRow(st, "no cards", lw)...)
	}
	cur := m.cur[tabCard][subProfiles]
	var rows []string
	for i, p := range c.profiles {
		s, word := theme.Inactive, ""
		text, sub := st.Gray[3], st.Gray[2]
		switch {
		case p.name == c.active:
			s, word = theme.Active, "active"
		case !p.avail:
			text, sub, word = st.Gray[1], st.Gray[0], "unavailable"
		}
		segs := []seg{
			{t: "  "},
			{t: theme.Glyph(s), c: st.Color(s), glyph: true},
			{t: " " + col(p.desc, nameW), c: text},
			{t: padLeft(strconv.Itoa(p.sinks), numW), c: sub},
			{t: padLeft(strconv.Itoa(p.sources), numW), c: sub},
			{t: "   " + word, c: sub},
		}
		rows = append(rows, line(st, segs, lw, i == cur, nil))
	}
	return append([]string{head}, m.withMenu(rows, cur, avail-1, lw)...)
}

// streamList — потоки приложений: app, media, output, volume, state.
func (m model) streamList(lw, avail int) []string {
	st := m.st
	rec := m.sub[tabApps] == subRecording
	appW, devW, barW, stateW := 18, 24, 10, 12
	medW := max(lw-4-appW-devW-barW-pctW-2-stateW, 8)
	devName_ := "output"
	if rec {
		devName_ = "input"
	}
	head := line(st, []seg{{t: "    " + padTo("app", appW) + padTo("media", medW) + padTo(devName_, devW) +
		padTo("volume", barW+pctW+2) + "state", c: st.Gray[0]}}, lw, false, nil)
	list := m.streams()
	if len(list) == 0 {
		word := "no apps playing"
		if rec {
			word = "no apps recording"
		}
		return append([]string{head}, dimRow(st, word, lw)...)
	}
	cur := m.cur[tabApps][m.sub[tabApps]]
	var rows []string
	for i, s := range list {
		sel := i == cur
		state := streamState(s)
		dev := "—"
		pinned := false
		if d, ok := m.snap.deviceAt(s.out, s.dev); ok {
			dev, pinned = devName(d), m.snap.pinnedStream(s)
		}
		med := media(s)
		if med == "" {
			med = "—"
		}
		segs := []seg{
			{t: "  "},
			{t: theme.Glyph(state), c: st.Color(state), glyph: true},
			{t: " " + col(appName(s), appW), c: st.Gray[3]},
			{t: col(med, medW), c: st.Gray[2]},
		}
		if pinned {
			name := ansi.Truncate(dev, devW-9, "…")
			segs = append(segs, seg{t: name, c: st.Gray[3]}, seg{t: padTo(" · pinned", devW-lipgloss.Width(name)), c: st.Gray[1]})
		} else {
			segs = append(segs, seg{t: col(dev, devW), c: st.Gray[2]})
		}
		segs = append(segs, bar(st, percent(s.vol), barW, s.mute, sel)...)
		segs = append(segs, seg{t: padLeft(pct(percent(s.vol)), pctW) + "  ", c: st.Gray[3]})
		if m.ask != "" && m.ask == strconv.Itoa(s.index) {
			segs = append(segs, seg{t: " reset? ", c: st.Gray[3], bg: st.Tint[theme.Inactive], glyph: true})
		} else {
			wc := st.Gray[2]
			if s.mute {
				wc = st.Color(theme.Off)
			}
			segs = append(segs, seg{t: streamWord(s), c: wc, glyph: s.mute})
		}
		rows = append(rows, line(st, segs, lw, sel, nil))
	}
	return append([]string{head}, m.withMenu(rows, cur, avail-1, lw)...)
}

// ── правая колонка ────────────────────────────────────────────────────

// cells — холст из знаков: каждая клетка — один знак со своим стилем.
type cells [][]string

func newCells(rows, cols int) cells {
	c := make(cells, rows)
	for i := range c {
		c[i] = make([]string, cols)
		for j := range c[i] {
			c[i][j] = " "
		}
	}
	return c
}

// put — текст t в строку r с колонки col, стилем s.
func (c cells) put(r, col int, t string, s lipgloss.Style) {
	if r < 0 || r >= len(c) {
		return
	}
	for i, ch := range []rune(t) {
		if x := col + i; x >= 0 && x < len(c[r]) {
			c[r][x] = s.Render(string(ch))
		}
	}
}

func (c cells) lines() []string {
	out := make([]string, len(c))
	for i, r := range c {
		out[i] = strings.Join(r, "")
	}
	return out
}

// Колонки правой части.
const (
	scaleLabel = 1  // подписи шкалы громкости (3 знака)
	scaleTick  = 4  // черта у подписи
	scaleBar   = 5  // полоса громкости (2 знака)
	meterL     = 9  // столбик L (2 знака)
	meterR     = 12 // столбик R (2 знака)
	meterLabel = 15 // подписи dBFS
	meterTop   = 5  // первая строка индикатора
)

// eighths — доли клетки снизу: пусто, ▁ … █.
var eighths = []string{" ", "▁", "▂", "▃", "▄", "▅", "▆", "▇", "█"}

// rightColumn — шкала громкости 0…150 % слева, крупно проценты и
// децибелы, под ними индикатор уровня L и R с отметками пиков.
func (m model) rightColumn(d device, ih int) []string {
	st := m.st
	c := newCells(ih, rightW)
	bottom := ih - 3 // последняя строка шкал
	if bottom < meterTop+2 {
		return c.lines()
	}
	n := bottom // строки шкалы громкости: 1…bottom

	// Шкала громкости: подписи через 25 %, 100 % ярче.
	used := map[int]bool{}
	for v := MaxPercent; v >= 0; v -= 25 {
		r := 1 + (n - 1) - int(math.Round(float64(v)/MaxPercent*float64(n-1)))
		if used[r] {
			continue
		}
		used[r] = true
		col := st.Gray[1]
		if v == 100 {
			col = st.Gray[3]
		}
		c.put(r, scaleLabel, padLeft(strconv.Itoa(v), 3), fg(col))
		c.put(r, scaleTick, "─", fg(col))
	}
	p := percent(d.vol)
	fill, handle := st.Gray[2], st.Gray[3]
	if d.mute {
		fill, handle = st.Gray[0], st.Gray[1]
	}
	units := int(math.Round(float64(min(p, MaxPercent)) / MaxPercent * float64(n*8)))
	for j := range n { // снизу вверх
		r := bottom - j
		f := min(max(units-j*8, 0), 8)
		col := fill
		if f > 0 && (units-1)/8 == j {
			col = handle // верх полосы — ручка
		}
		c.put(r, scaleBar, strings.Repeat(eighths[f], 2), lipgloss.NewStyle().Foreground(col).Background(st.MeterOff))
	}
	c.put(bottom+1, scaleBar-1, "vol", fg(st.Gray[1]))

	// Крупно: проценты, децибелы, выключено.
	big := lipgloss.NewStyle().Foreground(st.Gray[3]).Bold(true)
	c.put(1, meterL, padTo(centered(pct(p), rightW-meterL), rightW-meterL), big)
	c.put(2, meterL, centered(decibels(d.vol), rightW-meterL), fg(st.Gray[2]))
	if d.mute {
		c.put(3, meterL, centered(theme.GlyphOff+" muted", rightW-meterL), fg(st.Color(theme.Off)))
	}

	// Индикатор уровня: сегмент на строку, цвет — по уровню сегмента.
	k := bottom - meterTop + 1
	running := m.mtr != nil
	for j := range k {
		r := bottom - j
		lo := float64(j) / float64(k)
		center := segDB(float64(j)+0.5, k)
		col := meterColor(st, center)
		for ch, x := range []int{meterL, meterR} {
			lit := running && deflection(m.lvl.db[ch]) > lo
			pk := running && m.lvl.peak[ch] > MeterFloor+1 && int(deflection(m.lvl.peak[ch])*float64(k)-1e-9) == j
			cc := st.Faint(col)
			if lit || pk {
				cc = col
			}
			c.put(r, x, "▆▆", fg(cc))
		}
	}
	marks := map[int]bool{}
	for _, v := range []int{0, -6, -12, -18, -24, -36, -48, -60} {
		j := min(int(deflection(float64(v))*float64(k)-1e-9), k-1)
		r := bottom - max(j, 0)
		if marks[r] || marks[r-1] || marks[r+1] {
			continue
		}
		marks[r] = true
		c.put(r, meterLabel, strconv.Itoa(v), fg(st.Gray[1]))
	}
	c.put(meterTop-1, meterLabel, "dBFS", fg(st.Gray[0]))
	c.put(bottom+1, meterL+1, "L", fg(st.Gray[1]))
	c.put(bottom+1, meterR+1, "R", fg(st.Gray[1]))
	pk := "—"
	if running {
		pk = fmt.Sprintf("%d %d", int(math.Round(m.lvl.peak[0])), int(math.Round(m.lvl.peak[1])))
	}
	c.put(bottom+2, meterL, "peak ", fg(st.Gray[0]))
	c.put(bottom+2, meterL+5, pk, fg(st.Gray[3]))
	return c.lines()
}

// centered — t посередине ширины w.
func centered(t string, w int) string {
	pad := max((w-lipgloss.Width(t))/2, 0)
	return strings.Repeat(" ", pad) + t
}

// segDB — уровень (dBFS) в середине сегмента номер pos (0 — нижний, может
// быть дробным) из k: обратная к deflection.
func segDB(pos float64, k int) float64 {
	want := pos / float64(k)
	lo, hi := MeterFloor, 0.0
	for range 30 {
		mid := (lo + hi) / 2
		if deflection(mid) < want {
			lo = mid
		} else {
			hi = mid
		}
	}
	return (lo + hi) / 2
}

// meterColor — цвет сегмента индикатора: до −18 — зелёный (как «активно»),
// до −6 — оранжевый, выше — красный. Это шкала Level из theme, только
// пороги — в децибелах.
func meterColor(st theme.Styles, db float64) color.Color {
	switch {
	case db >= -6:
		return st.Alert
	case db >= -18:
		return st.Paused
	}
	return st.Active
}
