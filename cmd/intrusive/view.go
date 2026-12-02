package main

import (
	"fmt"
	"image/color"
	"slices"
	"strings"
	"time"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"magicos/internal/theme"
)

// Окно — строчное, без рамки, как wifi. Сверху — заголовок и общее: как
// работают службы, какое действие сейчас требуется (самое важное, если
// ждут несколько помощников), nextday protection. Под линией с вкладками —
// настройки одного помощника. Внизу — подсказки и отступ (theme.BottomGap):
//
//	  intrusive helper
//	  services:           ● all running
//	  required action:    eye-saver · take a break
//	  nextday protection   off   on
//	─ ¹eye-saver ─ ²sleep-saver ─ ³neugier-guard ───────────────────
//	› enabled              off   on
//	  first warning        00h 45m   now 12:04
//	  idle reset           05m 00s
//	  lock time            01m 00s
//
// Вкладка sleep-saver:
//
//	› enabled                 off   on
//	  bed time                23:30  shared with clock
//	  first warning           00h 30m before bed
//	  ─────────────────────────────────────────────
//	  forced powermenu        +00h 30m from bed
//	  cancel quit autologout  off   on
//	  idle logout             off   on   00h 15m idle
//	  ─────────────────────────────────────────────
//	  night light             off   on   3400K  −02h 00m → −00h 30m  day 07:00
//
// Вкладка neugier-guard:
//
//	› enabled                 off   on
//	  arm after               00h 10m idle
//	  silent mode             off   on
//	  wait window             00m 05s to press win+q
//	  ↑↓ select · enter on/off · ←→ 1-3 tabs · q quit
const (
	blockW  = 77 // ширина окна: по строке night light
	valCol  = 25 // начало значений и переключателей: по подписи cancel quit autologout
	labelIn = 2  // отступ подписей
)

// screen — всё, что нужно для кадра.
type screen struct {
	st     theme.Styles
	now    time.Time
	snap   snapshot
	err    string
	tab    helper
	cursor int
	field  *field
	width  int // 0 — неизвестна
	hints  []theme.KeyHint
	help   bool // h зажата
}

func render(sc screen) string {
	st := sc.st.Pulse(sc.now) // мигающее — по часам
	w := blockW
	if sc.width > 0 {
		w = min(sc.width, blockW)
	}
	fg := func(c color.Color) lipgloss.Style { return lipgloss.NewStyle().Foreground(c) }
	label := fg(st.Gray[1])
	reading := func(name, val string) string {
		return strings.Repeat(" ", labelIn) + label.Render(pad(name, valCol-labelIn)) + val
	}

	var out []string
	add := func(r string) { out = append(out, ansi.Truncate(r, w, "…")) }

	// Верхний блок.
	for _, l := range []string{
		strings.Repeat(" ", labelIn) + fg(st.Gray[3]).Render("intrusive helper"),
		reading("services:", servicesValue(st, sc.snap)),
		reading("required action:", actionValue(st, sc.snap, sc.now)),
		toggleRow(st, "nextday protection", sc.snap.conf.Nextday, sc.cursor == cursorNextday, w),
	} {
		add(l)
	}

	// Линия с вкладками; вкладка помощника, который ждёт действия, мигает
	// красным. Справа — ошибка последнего действия.
	tabs := make([]theme.Tab, nHelpers)
	for h := range nHelpers {
		tabs[h] = theme.Tab{Key: theme.Superscript(int(h) + 1), Name: helperNames[h]}
		if sc.snap.wants(h) {
			tabs[h].State = theme.Alert
		}
	}
	sep := st.Tabs(tabs, int(sc.tab), w)
	// Пока строка правится — серым, что значит выбранная ячейка.
	note := ""
	if sc.field != nil {
		note = label.Render(" " + sc.field.cur().name + " ")
	}
	if sc.err != "" {
		note = fg(st.Color(theme.Error)).Render(" " + theme.GlyphError + " " + sc.err + " ")
	}
	if note != "" {
		sep = st.Tabs(tabs, int(sc.tab), max(w-lipgloss.Width(note)-1, 0)) + note + st.FrameLine(1)
		if lipgloss.Width(sep) > w { // узко: надпись не влезает — без неё
			sep = st.Tabs(tabs, int(sc.tab), w)
		}
	}
	out = append(out, sep)

	// Настройки помощника или, пока h зажата, подсказки сеткой.
	bar, fits := theme.HintBar(sc.hints, w-labelIn)
	if sc.help && !fits {
		for _, r := range st.HintGrid(sc.hints, w-labelIn) {
			add(strings.Repeat(" ", labelIn) + r)
		}
	} else {
		for i, r := range tabRows(sc.tab) {
			add(settingRow(st, sc, r, sc.cursor == i, w))
			if slices.Contains(groupsEnd(sc.tab), i) {
				add(strings.Repeat(" ", labelIn) + st.FrameLine(w-labelIn))
			}
		}
	}

	hints := hintLine(st, sc.hints)
	if !fits {
		hints = label.Render(bar)
	}
	add(strings.Repeat(" ", labelIn) + hints)
	return strings.Join(out, "\n") + theme.Gap()
}

// pad дополняет r пробелами (или обрезает) до ширины n.
func pad(r string, n int) string {
	r = ansi.Truncate(r, n, "…")
	return r + strings.Repeat(" ", max(n-lipgloss.Width(r), 0))
}

// servicesValue — работают ли службы включённых помощников: все — зелёным,
// какие-то нет — коралловым с именами, ни один не включён — серым.
func servicesValue(st theme.Styles, s snapshot) string {
	fail := s.failing()
	switch {
	case len(fail) > 0:
		names := make([]string, len(fail))
		for i, h := range fail {
			names[i] = helperNames[h]
		}
		return lipgloss.NewStyle().Foreground(st.Color(theme.Error)).
			Render(theme.GlyphError + " " + strings.Join(names, ", ") + " not running")
	case !s.anyEnabled():
		return st.Glyph(theme.Inactive) + lipgloss.NewStyle().Foreground(st.Gray[1]).Render(" all off")
	}
	return lipgloss.NewStyle().Foreground(st.Color(theme.Active)).Render(theme.GlyphActive + " all running")
}

// actionValue — самое важное из требуемых действий, без глифа: кто
// требует — красным, мигает; что сделать — серым, срок — ярко; сколько ещё
// ждут — тускло. Ничего не требуется — серое «none».
func actionValue(st theme.Styles, s snapshot, now time.Time) string {
	label := lipgloss.NewStyle().Foreground(st.Gray[1])
	a, ok := s.top()
	if !ok {
		return label.Render("none")
	}
	v := lipgloss.NewStyle().Foreground(st.Color(theme.Alert)).Render(helperNames[a.who]) + label.Render(" · "+a.what)
	if !a.deadline.IsZero() {
		v += " " + lipgloss.NewStyle().Foreground(st.Gray[3]).Render(countdown(a.deadline.Sub(now)))
	}
	if n := len(s.actions) - 1; n > 0 {
		v += lipgloss.NewStyle().Foreground(st.Gray[0]).Render(fmt.Sprintf("  +%d", n))
	}
	return v
}

// countdown — сколько осталось, «0:24»; прошедший срок — «0:00».
func countdown(d time.Duration) string {
	sec := max(int((d+time.Second-1)/time.Second), 0) // вверх: «0:01», пока не вышло
	return mmss(sec)
}

// mmss — секунды как «12:04» (минуты могут быть больше 59).
func mmss(sec int) string { return fmt.Sprintf("%d:%02d", sec/60, sec%60) }

// cursorBg — подложка строки: под курсором — тусклая серая, иначе нет.
func cursorBg(st theme.Styles, selected bool) (bg lipgloss.Style, cur string, text lipgloss.Style) {
	bg, cur, text = lipgloss.NewStyle(), " ", st.Header
	if selected {
		bg = bg.Background(st.Tint[theme.Inactive])
		cur, text = theme.GlyphCursor, st.Selected.Background(st.Tint[theme.Inactive])
	}
	return bg, cur, text
}

// toggleRow — настройка «выключено │ включено»: подпись и две кнопки, у
// текущего положения яркий фон (theme.Button). Строка под курсором — с
// курсором › и тусклой подложкой во всю ширину w.
func toggleRow(st theme.Styles, name string, on, selected bool, w int) string {
	bg, cur, text := cursorBg(st, selected)
	r := bg.Foreground(st.Gray[3]).Render(cur+" ") + text.Render(pad(name, valCol-labelIn))
	r += st.Button(theme.Off, "off", !on) + bg.Render(" ") + st.Button(theme.Active, "on", on)
	return r + bg.Render(strings.Repeat(" ", max(w-lipgloss.Width(r), 0)))
}

// settingRow — строка r вкладки: переключатель или ячейки значений
// (field.go). Пока строка правится, выбранная ячейка мигает, как блок на
// табло в clock.
func settingRow(st theme.Styles, sc screen, r rowID, selected bool, w int) string {
	switch r {
	case rEnabled:
		return toggleRow(st, rowNames[r], sc.snap.conf.enabled(sc.tab), selected, w)
	case rCancel:
		return toggleRow(st, rowNames[r], !sc.snap.conf.SleepSaver.LockLogout, selected, w)
	case rSilent:
		return toggleRow(st, rowNames[r], sc.snap.conf.NeugierGuard.Silent, selected, w)
	}
	bg, cur, text := cursorBg(st, selected)
	cells, tail := layout(r)
	row := bg.Foreground(st.Gray[3]).Render(cur+" ") + text.Render(pad(rowNames[r], valCol-labelIn))
	if cells[0].kind != cToggle {
		row += bg.Render(" ") // чтобы значения стояли под подписями кнопок «off on»
	}
	val, dim := bg.Foreground(st.Gray[3]), bg.Foreground(st.Gray[1])

	v := values(r, sc.snap)
	edit := -1 // ячейка, которая правится
	if f := sc.field; f != nil && f.row == r {
		v, edit = f.v, f.cell
	}
	blink := func(i int) bool { return i == edit && !theme.BlinkOn(sc.now, sc.field.picked) }
	for i, c := range cells {
		row += dim.Render(c.pre)
		if c.kind == cToggle {
			on := v[i] == 1
			b := st.Button
			if blink(i) {
				b = st.ButtonFaded // выбранная кнопка гаснет вместе с текстом
			}
			row += b(theme.Off, "off", !on) + bg.Render(" ") + b(theme.Active, "on", on)
			continue
		}
		n := val
		if i == edit {
			n = bg.Foreground(st.Blink(sc.now, sc.field.picked))
		}
		row += n.Render(cellText(c, v[i])) + dim.Render(c.post)
	}
	row += bg.Foreground(st.Gray[0]).Render(tail)

	switch {
	case r == rWarn && sc.snap.work >= 0:
		// Сколько уже наработано с последнего перерыва.
		row += bg.Foreground(st.Gray[0]).Render("   now ") + bg.Foreground(st.Gray[2]).Render(mmss(sc.snap.work))
	case r == rNight && sc.snap.nightError:
		row += bg.Foreground(st.Color(theme.Error)).Render("  " + theme.GlyphError + " wlsunset")
	}
	return row + bg.Render(strings.Repeat(" ", max(w-lipgloss.Width(row), 0)))
}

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
