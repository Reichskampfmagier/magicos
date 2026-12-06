package main

import (
	"fmt"
	"image/color"
	"strings"
	"time"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"magicos/internal/screenspy"
	"magicos/internal/theme"
)

// Окно — строчное, без рамки, как intrusive. Сверху — заголовок с
// мониторами (серыми, как устройство в wifi) и сводка: повтор, запись,
// место. Под линией с вкладками — настройки вкладки; у записи и повтора
// над параметрами — оценка места. Внизу — подсказки и отступ (theme.BottomGap):
//
//	  screenspy · HDMI-A-1 · HDMI-A-2
//	  instant replay:     ● HDMI-A-2 · 01m 00s
//	  recording:          ○ idle
//	  storage:            12.3 GB on disk · replay 160 MB in RAM
//	─ ¹screenshots ─ ²recording ─ ³instant replay ─────────────────────────
//	› area → clipboard     Print             file + clipboard
//	  area → editor        Ctrl+Print        swappy
//	  full screen          Shift+Print       all monitors
//	  ───────────────────────────────────────────────────────────────────
//	  folder               ~/Pictures/Screenshots  default · 1.2 GB
//	  auto-clean           off   on   030 days
//
// Вкладка recording:
//
//	› recording            start / stop         ● HDMI-A-1 3:12
//	  monitor              focused  HDMI-A-1  HDMI-A-2  all
//	  audio                off   on   on the first recorded monitor
//	  ───────────────────────────────────────────────────────────────────
//	  1 hour ≈ 9.0 GB per monitor
//	  fps                  060
//	  bitrate              20000 kbit/s
//	  folder               ~/Videos/Recordings  default · 4.1 GB
//	  auto-clean           off   on   030 days
//	  ───────────────────────────────────────────────────────────────────
//	  focused key          Mod4+Ctrl+Print   the focused monitor
//	  all monitors key     Mod4+Shift+Print  every monitor
//
// Вкладка instant replay:
//
//	› enabled              off   on
//	  HDMI-A-1             off   on
//	  HDMI-A-2             off   on   sound
//	  audio                off   on   on the first monitor by number
//	  ───────────────────────────────────────────────────────────────────
//	  in RAM ≈ 75 MB per monitor · 75 MB for 1 now
//	  buffer               01m 00s
//	  fps                  060
//	  bitrate              10000 kbit/s
//	  folder               ~/Videos/InstantReplays  default · 2.0 GB
//	  auto-clean           off   on   030 days
//	  ───────────────────────────────────────────────────────────────────
//	  save key             Mod4+Print        all replays
//	  ↑↓ select · enter on/off · ←→ 1-3 tabs · q quit
const (
	blockW  = 77 // ширина окна
	valCol  = 22 // начало значений: по самой длинной подписи
	labelIn = 2  // отступ подписей
	keyW    = 18 // ширина клавиши в строке клавиш: подписи справа — ровным столбцом
)

// keyTails — тусклая подпись справа от клавиши: что делает действие.
var keyTails = map[screenspy.Action]string{
	screenspy.AreaClip:   "file + clipboard",
	screenspy.AreaEdit:   "swappy",
	screenspy.Full:       "all monitors",
	screenspy.RecordOne:  "the focused monitor",
	screenspy.RecordAll:  "every monitor",
	screenspy.ReplaySave: "all replays",
}

func render(m model) string {
	st := m.st.Pulse(m.now) // мигающее — по часам
	w := blockW
	if m.width > 0 {
		w = min(m.width, blockW)
	}
	fg := func(c color.Color) lipgloss.Style { return lipgloss.NewStyle().Foreground(c) }
	label := fg(st.Gray[1])
	reading := func(name, val string) string {
		return strings.Repeat(" ", labelIn) + label.Render(pad(name, valCol-labelIn)) + val
	}

	var out []string
	add := func(r string) { out = append(out, ansi.Truncate(r, w, "…")) }

	// Заголовок: «screenspy · HDMI-A-1 · HDMI-A-2», мониторы — серым.
	title := strings.Repeat(" ", labelIn) + fg(st.Gray[3]).Render("screenspy")
	for _, o := range m.snap.outputs {
		title += label.Render(" · " + o.Name)
	}
	add(title)
	add(reading("instant replay:", replayValue(st, m.snap)))
	add(reading("recording:", recordValue(st, m)))
	add(reading("storage:", storageValue(st, m.snap)))

	// Линия с вкладками; справа — что правится или ошибка.
	tabs := make([]theme.Tab, nTabs)
	for t := range nTabs {
		tabs[t] = theme.Tab{Key: theme.Superscript(int(t) + 1), Name: tabNames[t]}
	}
	if rec, _ := m.snap.recording(); len(rec) > 0 {
		tabs[tabRecord].State = theme.Active
	}
	if failed(m.snap) != "" {
		tabs[tabReplay].State = theme.Error
	}
	sep := st.Tabs(tabs, int(m.tab), w)
	note := ""
	if m.field != nil {
		note = label.Render(" " + m.field.cur().name + " ")
	}
	if m.err != "" {
		note = fg(st.Color(theme.Error)).Render(" " + theme.GlyphError + " " + m.err + " ")
	}
	if note != "" {
		sep = st.Tabs(tabs, int(m.tab), max(w-lipgloss.Width(note)-1, 0)) + note + st.FrameLine(1)
		if lipgloss.Width(sep) > w { // узко: надпись не влезает — без неё
			sep = st.Tabs(tabs, int(m.tab), w)
		}
	}
	out = append(out, sep)

	// Настройки вкладки или, пока h зажата, подсказки сеткой.
	hints := m.hints()
	bar, fits := theme.HintBar(hints, w-labelIn)
	if m.help && !fits {
		for _, r := range st.HintGrid(hints, w-labelIn) {
			add(strings.Repeat(" ", labelIn) + r)
		}
	} else {
		for i, r := range m.rows() {
			// Оценка места — над параметрами, от которых она зависит.
			if (r.kind == rFPS && r.tab == tabRecord) || r.kind == rBuffer {
				add(strings.Repeat(" ", labelIn) + estimate(st, m))
			}
			add(rowView(st, m, r, i == m.cursor, w))
			if r.line {
				add(strings.Repeat(" ", labelIn) + st.FrameLine(w-labelIn))
			}
		}
	}

	h := hintLine(st, hints)
	if !fits {
		h = label.Render(bar)
	}
	add(strings.Repeat(" ", labelIn) + h)
	return strings.Join(out, "\n") + theme.Gap()
}

// pad дополняет r пробелами (или обрезает) до ширины n.
func pad(r string, n int) string {
	r = ansi.Truncate(r, n, "…")
	return r + strings.Repeat(" ", max(n-lipgloss.Width(r), 0))
}

// human — размер для людей: «512 KB», «1.2 GB» (десятичные, как у дисков).
func human(n int64) string {
	const k = 1000
	switch {
	case n < k:
		return fmt.Sprintf("%d B", n)
	case n < k*k:
		return fmt.Sprintf("%.0f KB", float64(n)/k)
	case n < k*k*k:
		return fmt.Sprintf("%.0f MB", float64(n)/(k*k))
	}
	return fmt.Sprintf("%.1f GB", float64(n)/(k*k*k))
}

// failed — мониторы, чей повтор включён, но служба упала; "" — таких нет.
func failed(s snapshot) string {
	var outs []string
	for _, o := range s.replayOutputs() {
		if u := s.state.Replay[o]; u.Enabled && u.Active == "failed" {
			outs = append(outs, o)
		}
	}
	return strings.Join(outs, ", ")
}

// replayValue — повтор в сводке: какие мониторы пишутся и сколько секунд
// (зелёным), упавшие — коралловым, выключен — серым.
func replayValue(st theme.Styles, s snapshot) string {
	dim := lipgloss.NewStyle().Foreground(st.Gray[1])
	if f := failed(s); f != "" {
		return lipgloss.NewStyle().Foreground(st.Color(theme.Error)).Render(theme.GlyphError + " " + f + " failed")
	}
	var running []string
	for _, o := range s.replayOutputs() {
		if s.state.Replay[o].Running() {
			running = append(running, o)
		}
	}
	if len(running) == 0 {
		v := st.Glyph(theme.Inactive) + dim.Render(" off")
		if s.replayOn() {
			v += dim.Render(" · enabled, starts with sway")
		}
		return v
	}
	green := lipgloss.NewStyle().Foreground(st.Color(theme.Active))
	return green.Render(theme.GlyphActive+" "+strings.Join(running, " · ")) +
		dim.Render(" · "+duration(s.conf.Replay.Seconds))
}

// recordValue — запись в сводке: идёт — мониторы и время, мигает до тёмного
// (идёт то, что внимания не требует); запускается или останавливается —
// оранжевым; нет — серое «idle».
func recordValue(st theme.Styles, m model) string {
	if m.busy != "" {
		return lipgloss.NewStyle().Foreground(st.Color(theme.Progress)).Render(theme.GlyphProgress + " " + m.busy)
	}
	rec, since := m.snap.recording()
	if len(rec) == 0 {
		return st.Glyph(theme.Inactive) + lipgloss.NewStyle().Foreground(st.Gray[1]).Render(" idle")
	}
	c := st.SlowBlink(m.now, st.Color(theme.Active))
	return lipgloss.NewStyle().Foreground(c).Render(theme.GlyphActive + " " + strings.Join(rec, " · ") + " " + elapsed(since, m.now))
}

// storageValue — сколько места занимают все папки screenspy на диске и
// сколько памяти — работающий повтор.
func storageValue(st theme.Styles, s snapshot) string {
	val := lipgloss.NewStyle().Foreground(st.Gray[2])
	dim := lipgloss.NewStyle().Foreground(st.Gray[1])
	var disk int64
	for _, n := range s.sizes {
		disk += n
	}
	v := val.Render(human(disk)) + dim.Render(" on disk · ")
	if ram := s.replayRAM(); ram > 0 {
		return v + dim.Render("replay ") + val.Render(human(int64(ram))) + dim.Render(" in RAM")
	}
	return v + dim.Render("replay not in RAM")
}

// estimate — оценка над настройками вкладки: у записи — сколько займёт час
// на диске, у повтора — сколько памяти займёт буфер.
func estimate(st theme.Styles, m model) string {
	val := lipgloss.NewStyle().Foreground(st.Gray[2])
	dim := lipgloss.NewStyle().Foreground(st.Gray[0])
	c := m.snap.conf
	switch m.tab {
	case tabRecord:
		one := screenspy.HourBytes(c.Record.Bitrate, false)
		v := dim.Render("1 hour ≈ ") + val.Render(human(one)) + dim.Render(" per monitor")
		if c.Record.Audio {
			v += dim.Render(" · sound +" + human(screenspy.HourBytes(0, true)))
		}
		return v
	case tabReplay:
		one := screenspy.ReplayBytes(c.Replay.Seconds, c.Replay.Bitrate, false)
		v := dim.Render("in RAM ≈ ") + val.Render(human(one)) + dim.Render(" per monitor")
		if n := len(m.snap.replayEnabled()); n > 0 {
			total := one * int64(n)
			if m.snap.soundOutput() != "" {
				total += screenspy.ReplayBytes(c.Replay.Seconds, 0, true)
			}
			v += dim.Render(fmt.Sprintf(" · %s for %d now", human(total), n))
		}
		return v
	}
	return ""
}

// elapsed — сколько идёт запись: «3:12» или «1:03:12».
func elapsed(since, now time.Time) string {
	if since.IsZero() {
		return ""
	}
	s := max(int(now.Sub(since)/time.Second), 0)
	if s >= 3600 {
		return fmt.Sprintf("%d:%02d:%02d", s/3600, s%3600/60, s%60)
	}
	return fmt.Sprintf("%d:%02d", s/60, s%60)
}

// duration — секунды как «01m 00s».
func duration(sec int) string { return fmt.Sprintf("%02dm %02ds", sec/60, sec%60) }

// cursorBg — подложка строки: под курсором — тусклая серая, иначе нет.
func cursorBg(st theme.Styles, selected bool) (bg lipgloss.Style, cur string, text lipgloss.Style) {
	bg, cur, text = lipgloss.NewStyle(), " ", st.Header
	if selected {
		bg = bg.Background(st.Tint[theme.Inactive])
		cur, text = theme.GlyphCursor, st.Selected.Background(st.Tint[theme.Inactive])
	}
	return bg, cur, text
}

// toggle — кнопки «off on» (theme.Button); faded — выбранная кнопка гаснет
// (правится эта ячейка).
func toggle(st theme.Styles, bg lipgloss.Style, on, faded bool) string {
	b := st.Button
	if faded {
		b = st.ButtonFaded
	}
	return b(theme.Off, "off", !on) + bg.Render(" ") + b(theme.Active, "on", on)
}

// rowView — строка r вкладки.
func rowView(st theme.Styles, m model, r row, selected bool, w int) string {
	bg, cur, text := cursorBg(st, selected)
	line := bg.Foreground(st.Gray[3]).Render(cur+" ") + text.Render(pad(r.name(), valCol-labelIn))
	val, dim := bg.Foreground(st.Gray[3]), bg.Foreground(st.Gray[0])
	c := m.snap.conf

	f := m.field
	if f != nil && f.row != r {
		f = nil
	}
	blink := func(i int) bool { return f != nil && i == f.cell && !theme.BlinkOn(m.now, f.picked) }
	v := values(r, m.snap)
	if f != nil {
		v = f.v
	}
	num := func(i int, cl cell) string {
		s := val
		if f != nil && i == f.cell {
			s = bg.Foreground(st.Blink(m.now, f.picked))
		}
		return dim.Render(cl.pre) + s.Render(fmt.Sprintf("%0*d", cl.digits, v[i])) + dim.Render(cl.post)
	}
	ask := ""
	if selected && m.ask != "" {
		ask = " " + st.Chip(askColor(m.ask), m.ask)
	}

	switch r.kind {
	case rKey, rFolder, rFPS, rBitrate, rBuffer, rRecord:
		line += bg.Render(" ") // чтобы значения стояли под подписями кнопок «off on»
	}
	switch r.kind {
	case rKey:
		k := c.Key(r.action)
		switch {
		case m.capture && selected:
			line += bg.Foreground(st.Blink(m.now, m.picked)).Render(pad("press keys…", keyW))
		case ask != "":
			line += val.Render(pad(k, keyW)) + ask
		default:
			line += val.Render(pad(k, keyW)) + dim.Render(keyTails[r.action])
			if k != screenspy.DefaultKeys[r.action] {
				line += dim.Render(" · default " + screenspy.DefaultKeys[r.action])
			}
		}
	case rFolder:
		if m.text != nil && selected {
			line += val.Render(string(m.text)) + bg.Foreground(st.Blink(m.now, m.picked)).Render(theme.GlyphCaret)
		} else {
			line += val.Render(screenspy.Short(folderDir(r, c)))
			tail := " · "
			if folderValue(r, c) == "" {
				tail = "  default · "
			}
			line += dim.Render(tail) + bg.Foreground(st.Gray[2]).Render(human(m.snap.sizes[r.tab.kind()]))
		}
	case rClean:
		line += toggle(st, bg, v[0] == 1, blink(0)) + num(1, layout(r, m.snap)[1])
	case rRecord:
		rec, since := m.snap.recording()
		act := "start"
		if len(rec) > 0 {
			act = "stop"
		}
		line += val.Render(pad(act, keyW)) + ask
		switch {
		case m.busy != "":
			line += bg.Foreground(st.Color(theme.Progress)).Render(" " + theme.GlyphProgress + " " + m.busy)
		case len(rec) > 0:
			line += bg.Foreground(st.SlowBlink(m.now, st.Color(theme.Active))).Render(
				" " + theme.GlyphActive + " " + strings.Join(rec, " · ") + " " + elapsed(since, m.now))
		case ask == "":
			line += dim.Render(strings.Join(recordTargets(c.Record.Output, m.snap.outputs), " · "))
		}
	case rRecAudio:
		line += toggle(st, bg, c.Record.Audio, false) + dim.Render("   on the first recorded monitor")
	case rReplayOn:
		line += toggle(st, bg, m.snap.replayOn(), false)
	case rSound:
		line += toggle(st, bg, c.Replay.Sound, false) + dim.Render("   on the first monitor by number")
	case rRecOutput:
		for i, o := range recOptions(m.snap) {
			if i > 0 {
				line += bg.Render(" ")
			}
			b := st.Button
			if blink(0) && i == v[0] {
				b = st.ButtonFaded
			}
			line += b(theme.Inactive, o, i == v[0])
		}
	case rMonitor:
		u := m.snap.state.Replay[r.output]
		line += toggle(st, bg, u.Enabled, false)
		connected := false
		for _, o := range m.snap.outputs {
			connected = connected || o.Name == r.output
		}
		switch {
		case u.Enabled && u.Active == "failed":
			line += bg.Foreground(st.Color(theme.Error)).Render("   " + theme.GlyphError + " failed")
		case !connected:
			line += dim.Render("   disconnected")
		case u.Enabled && !u.Running():
			line += dim.Render("   not running")
		}
		if m.snap.soundOutput() == r.output {
			line += bg.Foreground(st.Color(theme.Active)).Render("   sound")
		}
	default: // числа
		for i, cl := range layout(r, m.snap) {
			line += num(i, cl)
		}
	}
	return line + bg.Render(strings.Repeat(" ", max(w-lipgloss.Width(line), 0)))
}

// folderDir — папка строки, как её видно (своя или по умолчанию).
func folderDir(r row, c screenspy.Settings) string { return c.Dir(r.tab.kind()) }

// hintLine — подсказки клавиш: клавиша ярче, действие тише, между ними « · ».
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

// askColor — цвет вопроса: начать запись — зелёный, как идущая запись;
// остановить и сохранить — оранжевый, ровно (остановка); сброс — серый.
func askColor(q string) theme.State {
	switch q {
	case askStart:
		return theme.Active
	case askStop:
		return theme.Paused
	}
	return theme.Inactive
}
