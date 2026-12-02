package main

import (
	"fmt"
	"image/color"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"charm.land/lipgloss/v2"

	"magicos/internal/clock"
	"magicos/internal/theme"
)

// Новый вид экрана времени (по схеме clock_time_screen_instrument_v3):
//
//	┌─ ¹time ─ ²timer ─ ³alarm ─ ⁴calendar ─ ⁵stopwatch ─────────────┐
//	│  циферблат  │ zone:           europe/kyiv, UTC+2               │
//	│             │ clockd service: ● active                         │
//	│             │ alert volume:   [▮▮▮▮▮▮▮▮▮▮▮▮▮▮▮▮▮▮▮▮] 30%       │
//	│             ├──────────────────────────────────────────────────┤
//	│             │               local time and date                │
//	│             │            12:34:56 (крупно)                     │
//	│             │            ▪▪▪▪▪▪▪▪▪▪▪▪▪ (секунды, зелёным)      │
//	│             │            tue 24-11-2026 (чуть крупнее)         │
//	├─────────────┴────────────────────────┬─────────────────────────┤
//	│                 T    A,N             │ ▒▒▒▒▒ ▒▒▒▒▒ ▒▒▒▒▒ ▒▒▒▒▒ │
//	│ ├──┼──┼──┼──┼╂─┼┼─┼──┼┼─┤            │  TMR   ALM   STW   NTF  │
//	│ 00 03 06 09 12 15 18 21 24           │ ▒▒▒▒▒ ▒▒▒▒▒ ▒▒▒▒▒ ▒▒▒▒▒ │
//	└──────────── ←→ 1-5 screens · v volume · q quit ─────────────────┘
//
// Подсказки — как на других экранах: в нижней линии строкой, если
// влезают; иначе «h help», и пока h зажата, сеткой на месте содержимого.

// panelLook — окно рисуется в рамке (на любом экране); иначе — слишком
// тесно, без рамки.
func (m model) panelLook() bool {
	return m.width >= 24 && m.height >= 8
}

// panelTabs — вкладки в порядке цифр: ¹time … ⁵stopwatch.
func (m model) panelTabs() ([]theme.Tab, int) {
	tabs := make([]theme.Tab, nScreens)
	cur := 0
	for i := range tabs {
		s, _ := keyScreen(string(rune('1' + i)))
		tabs[i] = theme.Tab{Key: theme.Superscript(i + 1), Name: screenNames[s]}
		if m.screenRinging(s) {
			tabs[i].State = theme.Alert
		}
		if s == m.scr {
			cur = i
		}
	}
	return tabs, cur
}

// panelView — весь кадр в новом виде и крупный текст в нём.
func (m model) panelView(st theme.Styles) (string, []bigText) {
	iw := m.width - 2
	tabs, cur := m.panelTabs()
	top := st.Tabs(tabs, cur, iw)
	hint, fits := theme.HintBar(m.hints(), m.hintWidth())
	if m.name.on && !fits {
		hint = theme.HintLine(m.hints()) // h сейчас — буква имени; рамка обрежет
	}
	hint = " " + st.Hint.Render(hint) + " "
	bottom := st.FrameLabel(iw, hint)
	if cut := m.frameCut(); cut >= 0 {
		// Подсказки — по центру; стык с клеткой кнопок — если не под ними.
		left := (iw - lipgloss.Width(hint)) / 2
		if cut < left || cut >= left+lipgloss.Width(hint) {
			bottom = st.FrameLabelJoint(iw, hint, cut)
		}
	}

	h := m.height - 2 // строк внутри рамки
	var rows []string
	var big []bigText
	switch {
	case m.scr == scrTime && m.gridShown():
		rows = place(iw, h, lipgloss.JoinVertical(lipgloss.Left, st.HintGrid(m.hints(), iw)...))
	case m.scr == scrTime && !m.set.on:
		rows, big = m.timePanel(st, iw, h)
	default:
		if r, b := m.listPanel(st, iw, h); r != nil {
			rows, big = r, b // новый вид экранов таймеров и будильников
			break
		}
		// Остальные экраны (и громкость): содержимое по центру, с отступом
		// в строку сверху и снизу. Линия во всю ширину стыкуется с рамкой.
		body, b := m.body(st, iw, h-2)
		rows, big = place(iw, h, body), b
	}
	return st.Panel(m.width, top, rows, bottom), big
}

// listPanel — новый вид экрана таймеров (timerpanel.go) или будильников
// (alarmpanel.go); nil — это другой экран, открыты настройки или тесно.
func (m model) listPanel(st theme.Styles, w, h int) ([]string, []bigText) {
	if m.set.on {
		return nil, nil
	}
	switch m.scr {
	case scrTimer:
		return m.timerPanel(st, w, h)
	case scrAlarm:
		return m.alarmPanel(st, w, h)
	case scrStopwatch:
		return m.watchPanel(st, w, h)
	case scrCalendar:
		return m.calPanel(st, w, h) // меню дня и списки событий (calpanel.go)
	}
	return nil, nil
}

// frameCut — где в нижней линии рамки стык «┴» с вертикальной линией
// клетки над ней; -1 — стыка нет.
func (m model) frameCut() int {
	if !m.panelLook() || m.set.on || m.gridShown() {
		return -1
	}
	switch m.scr {
	case scrTime:
		return m.bottomCut()
	case scrStopwatch:
		if l, ok := m.watchLayout(m.width-2, m.height-2); ok {
			return l.split
		}
	}
	return -1
}

// place — содержимое по центру поля w×h, построчно.
func place(w, h int, body string) []string {
	return strings.Split(lipgloss.Place(w, h, lipgloss.Center, lipgloss.Center, body), "\n")
}

// Ширина подписи в строках «zone:», «clockd service:», «alert volume:».
const labelW = 17

// DayRows — сколько строк занимает клетка суток вместе с линией над ней.
const DayRows = 4

// Дата под часами — чуть крупнее обычного текста: шрифт в
// DateBlock·DateNum/DateDen = 1,25 раза больше, в блоке на DateBlock строк.
const (
	DateBlock = 2
	DateNum   = 5
	DateDen   = 8
)

// infoRows — строк в клетке сведений: пояс, служба, громкость и, если
// включено, время сна.
func (m model) infoRows() int {
	if m.sleep.On {
		return 4
	}
	return 3
}

// timePanel — нутро экрана времени шириной w и высотой h.
func (m model) timePanel(st theme.Styles, w, h int) ([]string, []bigText) {
	// Внизу шкала суток, справа от неё — кнопки модулей (bottomCut).
	split := m.bottomCut()
	dayW := w
	if split >= 0 {
		dayW = split
	}
	hasDay := dayHour(dayW) >= 1 && h-DayRows >= 5
	upper := h
	if hasDay {
		upper = h - DayRows
	} else {
		split = -1
	}

	// Слева циферблат, если ему хватает места.
	face, faceW, big := m.panelDial(st, w, upper)
	right := w
	if faceW > 0 {
		right = w - faceW - 1
	}

	// Справа клетки: сверху сведения, под ними время и дата. Тесно —
	// сведения пропадают, чтобы время осталось крупным.
	var rightRows []string
	timeH := upper
	if upper-m.infoRows()-1 >= TimeCellMin && right >= labelW+meterCols+4 {
		info, b := m.timeInfo(st, right, len(big))
		big = append(big, b...)
		rightRows = append(info, strings.Repeat("─", right))
		timeH = upper - m.infoRows() - 1
	}
	cell, b := m.timeCell(st, right, timeH, len(big))
	big = append(big, b...)
	rightRows = append(rightRows, cell...)

	line := lipgloss.NewStyle().Foreground(st.Line)
	rows := make([]string, 0, h)
	for i, r := range rightRows {
		if faceW == 0 {
			rows = append(rows, styleRule(line, r))
			continue
		}
		bar := "│"
		if strings.HasPrefix(r, "─") {
			bar = "├"
		}
		rows = append(rows, face[i]+line.Render(bar)+styleRule(line, r))
	}
	if !hasDay {
		return rows, big
	}
	day, b := m.dayScale(st, dayW, len(big)) // последней: её картинка фона — после остальных
	big = append(big, b...)

	// Линия над нижними клетками: стык с циферблатом сверху и с клеткой
	// кнопок снизу.
	sep := []rune(strings.Repeat("─", w))
	if faceW > 0 {
		sep[faceW] = '┴'
	}
	if split >= 0 {
		sep[split] = '┬'
		if faceW == split {
			sep[split] = '┼'
		}
	}
	rows = append(rows, line.Render(string(sep)))
	if split < 0 {
		return append(rows, day...), big
	}
	mods := m.moduleCell(st, w-split-1, len(day))
	for i, r := range day {
		rows = append(rows, r+line.Render("│")+mods[i])
	}
	return rows, big
}

// moduleButtons — сколько знаков занимает ряд кнопок модулей с полями.
const moduleButtons = 4*5 + 3 + 2

// bottomCut — где внизу (знак от левого края нутра рамки) кончается клетка
// шкалы суток и начинается клетка кнопок модулей; -1 — кнопкам нет места
// (или внизу не шкала, а громкость). Нужен и рамке: там стык ┴.
func (m model) bottomCut() int {
	if !m.panelLook() || m.scr != scrTime || m.set.on {
		return -1
	}
	w, h := m.width-2, m.height-2
	split := w - moduleButtons - 1
	if h-DayRows < 5 || dayHour(split) < 1 {
		return -1
	}
	return split
}

// moduleCell — клетка кнопок-индикаторов модулей шириной w и высотой h:
// таймеры, будильники, секундомеры, напоминания. Кнопки — вертикальные
// прямоугольники во всю высоту клетки, подпись — посередине. Кнопка горит
// цветом состояния модуля: зелёным — активен, красным мигает — сработал,
// серая — не активен.
func (m model) moduleCell(st theme.Styles, w, h int) []string {
	var cols [][]string
	for _, mod := range m.modules() {
		var fg color.Color
		if mod.blink {
			fg = st.SlowBlink(m.now, st.Color(mod.st)) // идёт — мигает спокойно, как Running
		}
		cols = append(cols, st.TallButton(mod.st, mod.name, mod.st != theme.Inactive, h, fg))
	}
	rows := make([]string, h)
	for i := range rows {
		var b []string
		for _, c := range cols {
			b = append(b, c[i])
		}
		rows[i] = lipgloss.PlaceHorizontal(w, lipgloss.Center, strings.Join(b, " "))
	}
	return rows
}

// module — модуль часов и его состояние для кнопки; blink — идёт
// (секундомер): кнопка спокойно мигает.
type module struct {
	name  string
	st    theme.State
	blink bool
}

// modules — состояния модулей: сработал — Alert, что-то идёт, стоит
// на паузе или включено — Active, иначе Inactive.
func (m model) modules() []module {
	state := func(alert, active bool) theme.State {
		switch {
		case alert:
			return theme.Alert
		case active:
			return theme.Active
		}
		return theme.Inactive
	}
	timerOn := false
	for _, t := range m.timers {
		timerOn = timerOn || t.Status == clock.Run || t.Status == clock.Pause
	}
	alarmOn := false
	for _, a := range m.alarms {
		alarmOn = alarmOn || a.Status == clock.On
	}
	watchOn := false // идёт или на паузе (сброшенный — на паузе с нулём)
	for _, w := range m.watches {
		watchOn = watchOn || w.Status == clock.Run || w.Acc > 0
	}
	eventOn := false
	for _, e := range m.events {
		eventOn = eventOn || e.Status == clock.On
	}
	return []module{
		{"TMR", state(m.timersPulsing(), timerOn), false},
		{"ALM", state(m.alarmsPulsing(), alarmOn), false},
		{"STW", state(false, watchOn), m.watchesRunning()},
		{"NTF", state(eventsRinging(m.events), eventOn), false},
	}
}

// TimeCellMin — меньше стольких строк клетке времени не дать: подпись,
// пустая, время в две строки, полоса секунд, дата.
const TimeCellMin = 7

// timeCell — клетка времени шириной w и высотой h: подпись, крупное
// время, полоса секунд, дата чуть крупнее обычного текста. id — номер
// первого места под крупный текст и картинки. Крупно не влезает —
// обычным шрифтом.
func (m model) timeCell(st theme.Styles, w, h, id int) ([]string, []bigText) {
	clock := m.now.Format("15:04:05")
	date := strings.ToLower(m.now.Format("Mon 02-01-2006"))
	caption := st.Header.Render("local time and date")

	var big []bigText
	parts := []string{caption}
	scale := min(7, (w-2)/len(clock), h-5) // подпись, пустая, полоса, дата в две строки
	barW := len(clock)
	if scale >= 2 {
		parts = append(parts, "", theme.Reserve(id, clock, scale))
		big = append(big, bigText{parts: []bigPart{{clock, st.Gray[3]}}, scale: scale, bold: true})
		barW = theme.SizedWidth(clock, scale) - scale // на полцифры уже с каждой стороны
	} else {
		parts = append(parts, st.Selected.Render(clock))
	}
	bar, b := m.secondsBar(st, barW, id+len(big))
	parts = append(parts, bar)
	big = append(big, b...)
	if dw := theme.SizedFracWidth(date, DateBlock, DateNum, DateDen); dw <= w && scale >= 2 {
		parts = append(parts, theme.ReserveBox(id+len(big), dw, DateBlock))
		big = append(big, bigText{parts: []bigPart{{date, st.Gray[3]}}, scale: DateBlock, num: DateNum, den: DateDen})
	} else {
		parts = append(parts, st.Selected.Render(date))
	}
	return place(w, h, lipgloss.JoinVertical(lipgloss.Center, parts...)), big
}

// styleRule — строка из одной линии «───» красится цветом рамки, остальные
// как есть.
func styleRule(line lipgloss.Style, r string) string {
	if strings.Trim(r, "─") == "" && r != "" {
		return line.Render(r)
	}
	return r
}

// panelDial — циферблат в левой части высотой h: строки шириной faceW
// (0 — циферблату нет места) и его картинка, если терминал умеет картинки.
// Циферблат не шире половины нутра и не шире того, что остаётся после
// клетки сведений справа: в тесноте он мельче, а не пропадает.
func (m model) panelDial(st theme.Styles, w, h int) ([]string, int, []bigText) {
	maxW := min(w/2, w-1-(labelW+meterCols+5)) // ширина клетки с полями
	var face string
	var big []bigText
	if m.gfx && m.cellW > 0 && m.cellH > 0 {
		side := min(h*m.cellH, (maxW-2)*m.cellW)
		rows, cols := (side+m.cellH-1)/m.cellH, (side+m.cellW-1)/m.cellW
		if rows < DialMinRows {
			return nil, 0, nil
		}
		face = theme.ReserveBox(0, cols, rows)
		big = []bigText{{dial: &dialSpec{size: side, t: m.now, st: st, marks: m.dialMarks(st)}}}
	} else {
		rows := min(h, (maxW-2)/2)
		if rows < DialMinRows {
			return nil, 0, nil
		}
		face = dial(st, m.now, rows)
	}
	faceW := lipgloss.Width(face) + 2
	return place(faceW, h, face), faceW, big
}

// timeInfo — строки сведений шириной w: часовой пояс, служба, громкость
// и, если включено, время сна. id — номер места под картинку шкалы
// громкости.
func (m model) timeInfo(st theme.Styles, w, id int) ([]string, []bigText) {
	val := lipgloss.NewStyle().Foreground(st.Gray[3])
	_, off := m.now.Zone()
	vol, big := m.volumeRow(st, id)
	rows := []string{
		infoLabel(st, "zone:") + val.Render(zoneName()+", "+utcOffset(off)),
		m.serviceRow(st),
		vol,
	}
	if m.sleep.On {
		rows = append(rows, infoLabel(st, "sleep:")+val.Render(sleepLine(m.sleep)))
	}
	return fitRows(rows, w), big
}

// infoLabel — подпись строки сведений: колонка шириной labelW.
func infoLabel(st theme.Styles, s string) string { return st.Header.Width(labelW).Render(" " + s) }

// fitRows обрезает строки по ширине w.
func fitRows(rows []string, w int) []string {
	for i, r := range rows {
		rows[i] = lipgloss.NewStyle().MaxWidth(w).Render(r)
	}
	return rows
}

// serviceRow — строка «clockd service»: работает — зелёным, недоступна —
// коралловым (ошибка).
func (m model) serviceRow(st theme.Styles) string {
	srv := theme.Active
	if m.client == nil || m.err != "" {
		srv = theme.Error
	}
	text := map[theme.State]string{theme.Active: " active", theme.Error: " inactive"}[srv]
	return infoLabel(st, "clockd service:") + st.Glyph(srv) + lipgloss.NewStyle().Foreground(st.Color(srv)).Render(text)
}

// volumeRow — строка «alert volume»: шкала и проценты. id — номер места
// под картинку шкалы.
func (m model) volumeRow(st theme.Styles, id int) (string, []bigText) {
	meter, big := m.volumeMeter(st, id)
	val := lipgloss.NewStyle().Foreground(st.Gray[3])
	return infoLabel(st, "alert volume:") + meter + val.Render(fmt.Sprintf("%d%%", m.volume)), big
}

// zoneName — имя часового пояса системы строчными («europe/kyiv»).
func zoneName() string { return strings.ToLower(tzName()) }

// tzName — имя часового пояса системы («Europe/Kyiv»): из TZ или из ссылки
// /etc/localtime. Не узналось — «local».
var tzName = sync.OnceValue(func() string {
	name := strings.TrimPrefix(os.Getenv("TZ"), ":")
	if name == "" {
		if p, err := filepath.EvalSymlinks("/etc/localtime"); err == nil {
			if _, after, ok := strings.Cut(p, "zoneinfo/"); ok {
				name = after
			}
		}
	}
	if name == "" {
		name = "local"
	}
	return name
})

// utcOffset — сдвиг от UTC: «UTC+2», «UTC-3», «UTC+5:30».
func utcOffset(sec int) string {
	sign := "+"
	if sec < 0 {
		sign, sec = "-", -sec
	}
	s := fmt.Sprintf("UTC%s%d", sign, sec/3600)
	if m := sec % 3600 / 60; m != 0 {
		s += fmt.Sprintf(":%02d", m)
	}
	return s
}

// dayHour — сколько знаков шкалы суток на час в клетке шириной w (поля
// по краям и место под подпись «24» за концом шкалы).
func dayHour(w int) int { return (w - 4) / 24 }

// dayScale — клетка суток шириной w: буквы предстоящего, шкала с
// ползунком «╂» на текущем времени и цветными полосками предстоящего
// (upcoming.go), под ней часы; фон — световой день и сон. id — номер
// места под картинку фона. nil — не влезает.
func (m model) dayScale(st theme.Styles, w, id int) ([]string, []bigText) {
	k := dayHour(w)
	if k < 1 {
		return nil, nil
	}
	n := 24 * k
	indent := max((w-n-2)/2, 1) // шкала с подписью «24» — посередине

	// Подписи часов через каждые три часа.
	hours := []rune(strings.Repeat(" ", n+2))
	for hr := 0; hr <= 24; hr += 3 {
		copy(hours[hr*k:], []rune(fmt.Sprintf("%02d", hr)))
	}

	// Шкала: засечки через три часа, ползунок — там, где сейчас, полоски
	// предстоящего — цветом вида. Ползунок важнее полоски.
	now := m.now
	hNow := float64(now.Hour()) + float64(now.Minute())/60 + float64(now.Second())/3600
	at := indent + min(int(hNow*float64(k)), n)
	marks := m.dayMarks(k, indent)
	row := make([]cell, w)
	for p := range row {
		i := p - indent
		r := ' '
		switch {
		case i < 0 || i > n:
		case i == 0:
			r = '├'
		case i == n:
			r = '┤'
		case i%(3*k) == 0:
			r = '┼'
		default:
			r = '─'
		}
		row[p] = cell{r, st.Line, nil}
		if ks, ok := marks[p]; ok && i >= 0 && i <= n {
			row[p] = cell{'┼', ks.color(st), nil}
		}
	}
	row[at] = cell{'╂', st.Gray[3], nil}

	// Световой день — очень тусклым жёлтым фоном, время сна — тёмно-
	// фиолетовым. Включено одно — фон на всю высоту клетки. Оба — день в
	// верхней половине, сон в нижней, граница ровно посередине (по линии
	// шкалы). Так получается только картинкой под текстом (kitty); знаками
	// — день в строке букв, сон в строке часов, шкала между ними без фона.
	night := sleepCells(m.sleep, k, indent)
	day := m.dayCells(k, indent)
	both := len(night) > 0 && len(day) > 0
	hourRow := make([]cell, w)
	for p := range hourRow {
		hourRow[p] = cell{' ', nil, nil}
		if i := p - indent; i >= 0 && i < len(hours) {
			hourRow[p] = cell{hours[i], nil, nil}
		}
	}
	letters := markLetterCells(st, w, marks)
	if band, b := m.dayBand(st, w, night, day, id); b != nil {
		row[0] = cell{band, nil, nil} // место под картинку: левый край строки шкалы (всегда пустой)
		return []string{renderCells(st, letters), renderCells(st, row), renderCells(st, hourRow)}, b
	}
	for i, r := range [][]cell{letters, row, hourRow} {
		for p := range r {
			switch {
			case night[p] && (!both || i == 2):
				r[p].bg = st.Night
			case day[p] && (!both || i == 0):
				r[p].bg = st.Day
			}
		}
	}
	return []string{renderCells(st, letters), renderCells(st, row), renderCells(st, hourRow)}, nil
}

// cell — знак строки с цветом (nil — цвет подписи) и фоном (nil — без фона).
type cell struct {
	r  rune
	c  color.Color
	bg color.Color
}
