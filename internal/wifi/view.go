package wifi

import (
	"image/color"
	"net"
	"strconv"
	"strings"
	"time"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"magicos/internal/theme"
)

// Окно — строчное, без рамки, как mnt. Сверху — заголовок, пункт radio
// и показания, справа от них — антенна; под ними — линия с вкладками,
// список, подсказки клавиш и отступ снизу (theme.BottomGap):
//
//	  wifi · wlan0
//	› radio         off │ on                                         антенна
//	  state:       ● connected                                       ……
//	  network:     home-5g  wpa3 · 5 GHz · ch 44
//	  vpn:         ● nl-124  198.51.100.7:51820
//	  signal:      ━━━━━━━━━━━━──────── −54 dBm excellent
//	  link speed:  tx 866 · rx 780 Mbit/s
//	─ available ─ known ─────────────────────────────────────────────────
//	 ● home-5g  ▂▄▆█ −54  wpa3  saved
//	   cafe     ▂▄▆_ −67  wpa
//	  enter disconnect · r rescan · a hidden · q quit
//
// В своём окне (--window) — то же в рамке theme.Panel, как у powermenu:
// заголовок — в верхней линии, подсказки клавиш — по центру нижней, линия
// с вкладками стыкуется с рамкой, всё тянется на ширину окна (антенна — у
// правого края).
const (
	blockW  = 74 // ширина окна с антенной
	valCol  = 15 // начало значений и переключателя
	hintCol = 27 // пояснение справа от переключателя
	labelIn = 2  // отступ подписей
)

// screen — всё, что нужно для кадра.
type screen struct {
	st       theme.Styles
	now      time.Time
	s        status
	d        diag
	hasDiag  bool
	width    int // 0 — неизвестна
	height   int // высота — только для окна
	window   bool
	mini     bool // только available; вместо vpn — адрес
	embedded bool // внутри другой программы: без заголовка, подсказок и отступа снизу
	av       antView
	list     listInput
	radio    bool // курсор на radio
	hints    []theme.KeyHint
	help     bool   // h зажата
	listErr  string // ошибка над списком
	vpn      vpnData
	mc       mapCell // карта справа от списка; cols 0 — нет
}

// render рисует окно шириной не больше width. В узком терминале антенна
// скрывается.
func render(sc screen) string {
	base, s := sc.st, sc.s
	st := base.Pulse(sc.now) // мигающее — по часам
	// С картой окно шире на неё: линия с вкладками — во всю ширину, список
	// дотягивается до высоты карты, подпись базы — под картой.
	mapW := 0
	if sc.mc.cols > 0 {
		mapW = mapGap + sc.mc.cols
	}
	w := blockW // ширина верхнего блока
	if sc.width > 0 {
		w = min(sc.width, blockW)
	}
	listW := w // ширина списка; карта — справа от него
	if sc.window {
		w = max(sc.width-WindowMargin, 0)
		listW = w - mapW
	}
	antenna := w >= blockW
	antW := sc.av.width()
	leftW := w // ширина показаний
	if antenna {
		leftW = w - antW - 1 // и знак воздуха до антенны
	}

	fg := func(c color.Color) lipgloss.Style { return lipgloss.NewStyle().Foreground(c) }
	label, value := fg(st.Gray[1]), fg(st.Gray[3])
	pad := func(r string, n int) string {
		r = ansi.Truncate(r, n, "…")
		return r + strings.Repeat(" ", max(n-lipgloss.Width(r), 0))
	}
	var out []string
	margin := "" // в окне — поле в знак слева: курсор не прилипает к рамке
	if sc.window {
		margin = " "
	}
	put := func(r string) { out = append(out, margin+r) }
	add := func(r string) { put(ansi.Truncate(r, w, "…")) }

	// Заголовок: «wifi · wlan0». В окне — в верхней линии рамки, во
	// встроенном — у хозяина.
	if !sc.window && !sc.embedded {
		title := strings.Repeat(" ", labelIn) + value.Render("wifi")
		if s.device != "" {
			title += label.Render(" · " + s.device)
		}
		add(title)
	}

	// radio и показания, справа — антенна.
	reading := func(name, val string) string {
		return strings.Repeat(" ", labelIn) + label.Render(pad(name, valCol-labelIn)) + val
	}
	left := []string{
		radioRow(base, s, leftW, sc.radio),
		reading("state:", stateValue(st, s)),
		reading("network:", networkValue(st, s, sc.d, sc.hasDiag)),
		reading("vpn:", vpnValue(st, sc.vpn)),
		reading("signal:", signalValue(st, s, sc.d, sc.hasDiag)),
		reading("link speed:", speedValue(st, s, sc.d, sc.hasDiag)),
	}
	if sc.mini {
		left[3] = reading("address:", addressValue(st, s))
	}
	for i, l := range left {
		if antenna {
			l = pad(l, leftW) + " " + antennaCell(st, s, sc.av, i, antW)
		}
		add(l)
	}

	// Линия между верхним блоком и списком: вкладки слева, справа —
	// сканирование или ошибка.
	tabs := make([]theme.Tab, nTabs)
	for i, n := range tabNames {
		tabs[i] = theme.Tab{Name: n}
	}
	if sc.mini {
		tabs = tabs[:tabKnown]
	}
	note := ""
	switch {
	case sc.listErr != "":
		note = fg(st.Color(theme.Error)).Render(" " + theme.GlyphError + " " + sc.listErr + " ")
	case s.on() && sc.list.scanning:
		note = fg(st.Color(theme.Progress)).Render(" scanning… ")
	}
	sepW := listW + mapW
	if sc.window {
		sepW = w + 2 // от рамки до рамки
	}
	sep := st.Tabs(tabs, int(sc.list.tab), sepW)
	if note != "" { // надпись — справа, перед последним знаком линии
		sep = st.Tabs(tabs, int(sc.list.tab), max(sepW-lipgloss.Width(note)-1, 0)) + note + st.FrameLine(1)
	}
	out = append(out, sep) // не add: с картой линия шире w, в окне — без поля

	// Список или, пока h зажата, подсказки сеткой.
	barW := listW - labelIn
	if sc.window {
		barW = w // по нижней линии рамки
	}
	bar, fits := theme.HintBar(sc.hints, barW)
	body := listLines(st, sc.list, listW)
	if sc.help && !fits {
		body = st.HintGrid(sc.hints, listW-labelIn)
		for i := range body {
			body[i] = strings.Repeat(" ", labelIn) + body[i]
		}
	}
	if mapW > 0 {
		for len(body) < mapRows {
			body = append(body, "")
		}
	}
	for i, r := range body {
		if mapW > 0 && i < mapRows {
			put(pad(r, listW) + strings.Repeat(" ", mapGap) + mapRow(sc.mc, i))
			continue
		}
		put(ansi.Truncate(r, listW, "…"))
	}

	if sc.embedded {
		return strings.Join(out, "\n") // подсказки и отступ снизу — у хозяина (Hints)
	}
	hints := hintLine(st, sc.hints)
	if !fits {
		hints = label.Render(bar)
	}
	credit := ""
	if mapW > 0 {
		credit = ansi.Truncate(mapCredit, sc.mc.cols, "")
	}
	if sc.window {
		if credit != "" { // подпись базы — под картой, справа
			put(strings.Repeat(" ", max(w-lipgloss.Width(credit), 0)) + fg(st.Gray[0]).Render(credit))
		}
		return windowPanel(st, sc, out, hints)
	}
	hints = strings.Repeat(" ", labelIn) + hints
	if credit != "" {
		hints = pad(hints, listW+mapW-lipgloss.Width(credit)) + fg(st.Gray[0]).Render(credit)
		out = append(out, hints)
	} else {
		add(hints)
	}
	return strings.Join(out, "\n") + theme.Gap()
}

// Окно (--window): рамка, внутри поле в знак слева и справа и пустая
// строка сверху и снизу. Размер окна (служба magicos-wifi) — такой, чтобы
// рядом со списком влезала карта vpn: это проверяет TestWindowFits.
const (
	WindowMargin    = 4 // знаков по бокам: рамка и поле с каждой стороны
	WindowFrameRows = 4 // строк сверху и снизу: рамка и пустая строка
)

// windowPanel — рамка окна вокруг строк rows: «wifi · wlan0» в верхней
// линии, подсказки клавиш hints — по центру нижней. Строки, что не
// влезли по высоте, отрезаются.
func windowPanel(st theme.Styles, sc screen, rows []string, hints string) string {
	w, h := max(sc.width, WindowMargin), max(sc.height-2, 0)
	iw := w - 2
	rows = append([]string{""}, rows...)
	for len(rows) < h {
		rows = append(rows, "")
	}
	top := st.FrameLine(1) + st.TabRow([]theme.Tab{{Name: "wifi"}}, 0)
	if sc.s.device != "" {
		top += lipgloss.NewStyle().Foreground(st.Gray[1]).Render("· " + sc.s.device + " ")
	}
	top += st.FrameLine(iw - lipgloss.Width(top))
	return st.Panel(w, top, rows[:min(len(rows), h)], st.FrameLabel(iw, " "+hints+" "))
}

// radioRow — пункт управления: своя подложка (как под строкой курсора),
// курсор ›, переключатель « off │ on » и пояснение справа. Не мигает,
// поэтому рисуется обычными стилями (base).
func radioRow(st theme.Styles, s status, w int, selected bool) string {
	bg := st.Tint[theme.Inactive]
	on := func(c color.Color) lipgloss.Style { return lipgloss.NewStyle().Foreground(c).Background(bg) }
	// Текущее положение — залито цветом состояния, текст тёмный.
	filled := func(c color.Color) lipgloss.Style {
		return lipgloss.NewStyle().Foreground(st.Bg).Background(c).Bold(true)
	}
	gap := func(n int) string { return on(nil).Render(strings.Repeat(" ", max(n, 0))) }

	cur := " "
	if selected {
		cur = theme.GlyphCursor
	}
	r := on(st.Gray[3]).Render(cur) + gap(1) + on(st.Gray[3]).Bold(true).Render("radio")
	r += gap(valCol - lipgloss.Width(r))
	offS, onS := on(st.Gray[1]), on(st.Gray[1])
	if s.off() {
		offS = filled(st.Color(theme.Off))
	}
	if s.on() {
		onS = filled(st.Color(theme.Active))
	}
	r += offS.Render(" off ") + on(st.Gray[0]).Render("│") + onS.Render(" on ")
	note := ""
	switch s.kind {
	case kHardOff:
		note = "locked"
	case kFailed:
		note = "unavailable"
	}
	if note != "" {
		r += gap(hintCol-lipgloss.Width(r)) + on(st.Gray[1]).Render(note)
	}
	return r + gap(w-lipgloss.Width(r))
}

func stateValue(st theme.Styles, s status) string {
	c := lipgloss.NewStyle().Foreground(st.Color(s.state()))
	v := c.Render(s.glyph() + " " + s.word())
	reason := s.reason
	if s.kind == kHardOff {
		reason = "blocked by hardware switch"
	}
	if reason != "" {
		v += lipgloss.NewStyle().Foreground(st.Gray[1]).Render(" · " + reason)
	}
	return v
}

// unknown — «—» для того, чего не знаем.
func unknown(st theme.Styles) string { return lipgloss.NewStyle().Foreground(st.Gray[1]).Render("—") }

func networkValue(st theme.Styles, s status, d diag, hasDiag bool) string {
	label := lipgloss.NewStyle().Foreground(st.Gray[1])
	switch {
	case s.kind == kIdle:
		n := strconv.Itoa(s.inRange) + " networks in range"
		if s.inRange == 1 {
			n = "1 network in range"
		}
		return label.Render("— · " + n)
	case !s.on() || s.network == "":
		return unknown(st)
	}
	v := lipgloss.NewStyle().Foreground(st.Gray[3]).Render(s.network)
	var parts []string
	if hasDiag {
		if sec := security(d.Security); sec != "" {
			parts = append(parts, sec)
		}
		if d.HasFreq {
			parts = append(parts, band(d.Freq))
		}
		if d.HasChannel {
			parts = append(parts, "ch "+strconv.Itoa(d.Channel))
		}
	}
	if len(parts) > 0 {
		v += label.Render("  " + strings.Join(parts, " · "))
	}
	return v
}

func signalValue(st theme.Styles, s status, d diag, hasDiag bool) string {
	if s.kind != kConnected || !hasDiag || !d.HasRSSI {
		return unknown(st)
	}
	n := filled(d.RSSI)
	return lipgloss.NewStyle().Foreground(st.Level(level(d.RSSI), 4)).Render(strings.Repeat(theme.GlyphMeter, n)) +
		lipgloss.NewStyle().Foreground(st.MeterOff).Render(strings.Repeat(theme.GlyphMeter, barLen-n)) + " " +
		lipgloss.NewStyle().Foreground(st.Gray[3]).Render(dBm(d.RSSI)) + " " +
		lipgloss.NewStyle().Foreground(st.Gray[1]).Render(quality(d.RSSI))
}

func speedValue(st theme.Styles, s status, d diag, hasDiag bool) string {
	if s.kind != kConnected || !hasDiag || (!d.HasTx && !d.HasRx) {
		return unknown(st)
	}
	label := lipgloss.NewStyle().Foreground(st.Gray[1])
	val := lipgloss.NewStyle().Foreground(st.Gray[3])
	var parts []string
	if d.HasTx {
		parts = append(parts, label.Render("tx ")+val.Render(strconv.Itoa(mbit(d.Tx))))
	}
	if d.HasRx {
		parts = append(parts, label.Render("rx ")+val.Render(strconv.Itoa(mbit(d.Rx))))
	}
	return strings.Join(parts, label.Render(" · ")) + label.Render(" Mbit/s")
}

// radioHints — клавиши, когда курсор на radio.
func radioHints(s status) []theme.KeyHint {
	quit := theme.KeyHint{Key: "q", Do: "quit"}
	switch {
	case s.on():
		return []theme.KeyHint{{Key: "enter", Do: "turn off"}, quit}
	case s.kind == kOff:
		return []theme.KeyHint{{Key: "enter", Do: "turn on"}, quit}
	case s.kind == kFailed:
		return []theme.KeyHint{{Key: "r", Do: "retry"}, quit}
	}
	return []theme.KeyHint{quit} // аппаратная блокировка: сделать ничего нельзя
}

// hintLine — подсказки клавиш для нижней линии: клавиша ярче, действие
// тише, между ними « · ».
func hintLine(st theme.Styles, hints []theme.KeyHint) string {
	key := lipgloss.NewStyle().Foreground(st.Gray[2])
	do := lipgloss.NewStyle().Foreground(st.Gray[1])
	sep := lipgloss.NewStyle().Foreground(st.Gray[0])
	var b strings.Builder
	for i, h := range hints {
		if i > 0 {
			b.WriteString(sep.Render(" · "))
		}
		b.WriteString(key.Render(h.Key) + do.Render(" "+h.Do))
	}
	return b.String()
}

// vpnValue — какое подключение VPN используется: включённое — зелёным
// с сервером, включается или выключается — оранжевым (мигает), сбой —
// коралловым. Ни одного — серым «○ off»: VPN не обязателен, но его
// отсутствие должно быть видно сразу. Список не прочитан — «—».
func vpnValue(st theme.Styles, v vpnData) string {
	r, ok := v.current()
	switch {
	case !v.loaded || v.err != "":
		return unknown(st)
	case !ok:
		return lipgloss.NewStyle().Foreground(st.Color(theme.Inactive)).Render(theme.GlyphInactive + " off")
	}
	state, glyph, word := vpnLook(r)
	label := lipgloss.NewStyle().Foreground(st.Gray[1])
	out := lipgloss.NewStyle().Foreground(st.Color(state)).Render(glyph + " " + r.name)
	if state == theme.Active {
		return out + label.Render("  "+r.endpoint)
	}
	return out + label.Render(" · "+word)
}

// mapRow — строка row карты: заполнители картинки или пусто, пока её нет
// у терминала.
func mapRow(mc mapCell, row int) string {
	if mc.id == 0 {
		return strings.Repeat(" ", mc.cols)
	}
	return theme.PlaceholderRow(mc.id, row, mc.cols)
}

// addressValue — адрес интерфейса (мини-версия, вместо vpn): по нему видно,
// что подключение не только к точке, но и к сети — DHCP выдал адрес.
func addressValue(st theme.Styles, s status) string {
	if s.kind != kConnected || s.device == "" {
		return unknown(st)
	}
	if a := ifaceAddr(s.device); a != "" {
		return lipgloss.NewStyle().Foreground(st.Gray[3]).Render(a)
	}
	return lipgloss.NewStyle().Foreground(st.Color(theme.Progress)).Render(theme.GlyphInactive + " waiting for address…")
}

// ifaceAddr — адрес IPv4 интерфейса, если его нет — глобальный IPv6; "" — ни того ни другого.
func ifaceAddr(name string) string {
	ifc, err := net.InterfaceByName(name)
	if err != nil {
		return ""
	}
	addrs, err := ifc.Addrs()
	if err != nil {
		return ""
	}
	v6 := ""
	for _, a := range addrs {
		n, ok := a.(*net.IPNet)
		if !ok {
			continue
		}
		if n.IP.To4() != nil {
			return n.IP.String()
		}
		if v6 == "" && n.IP.IsGlobalUnicast() {
			v6 = n.IP.String()
		}
	}
	return v6
}
