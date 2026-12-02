package main

import (
	"strings"

	"charm.land/lipgloss/v2"

	"magicos/internal/theme"
)

// Строчный вид — блок прямо под командой:
//
//	┌─ volume ─────────────────────────────────────────────────────────┐
//	│                                                                  │
//	│ out  ◉ Realtek ALC897 · speakers      ▬▬▬▬▬▬▬▬▬│▬▬▬   62 %  −12.4 dB │
//	│ in   × Blue Yeti                       ▬▬▬▬▬▬▬▬▬│▬▬▬   80 %     muted │
//	│ apps ◉ firefox · mpv playing   ◉ telegram recording               │
//	│                                                                  │
//	└──── ↑↓ row · +− volume · m mute · enter device · q quit ┘
//
// Enter открывает под строкой меню устройств: цифра — сразу по умолчанию.

// InlineW — ширина строчного вида с рамкой (в узком терминале — уже).
const InlineW = 92

// Колонки строки out и in.
const (
	labelW = 5  // «out», «in», «apps»
	pctW   = 6  // «150 %»
	dbW    = 10 // «−12.4 dB», «muted»
)

// inlineWidth — ширина блока.
func (m model) inlineWidth() int {
	if m.width > 0 {
		return min(m.width, InlineW)
	}
	return InlineW
}

// inlineRows — строки внутри рамки (без неё).
func (m model) inlineRows(iw int) []string {
	st := m.st
	if m.loadErr != "" && !m.loaded {
		return []string{"", line(st, []seg{{t: " " + theme.GlyphError + " " + m.loadErr, c: st.Color(theme.Error)}}, iw, false, nil), ""}
	}
	rows := []string{""}
	for i, out := range []bool{true, false} {
		rows = append(rows, m.deviceRow(out, iw, m.row == i && m.menu == nil))
		if m.menu != nil && m.menu.kind == menuDevice && m.menu.out == out {
			for _, r := range menuBox(st, m.menuTitle(), m.menuItems(), m.menu.sel, min(iw-labelW-2, 72), 12) {
				rows = append(rows, strings.Repeat(" ", labelW+1)+r)
			}
		}
	}
	rows = append(rows, m.appsRow(iw))
	if m.actErr != "" {
		rows = append(rows, line(st, []seg{{t: " " + theme.GlyphError + " " + m.actErr, c: st.Color(theme.Error)}}, iw, false, nil))
	}
	return append(rows, "")
}

// deviceRow — строка out или in: устройство по умолчанию, его громкость.
func (m model) deviceRow(out bool, iw int, sel bool) string {
	st := m.st
	label := "out"
	if !out {
		label = "in"
	}
	d, ok := m.snap.defaultDevice(out)
	if !ok {
		return line(st, []seg{{t: " " + padTo(label, labelW), c: st.Gray[1]}, {t: "  —  no device", c: st.Gray[1]}}, iw, sel, nil)
	}
	state := m.snap.devState(d)
	rest := iw - 1 - labelW - 2 - 2 - pctW - dbW - 1
	barW := min(max(rest/3, 6), 24)
	nameW := rest - barW
	name := fullName(d)
	nameC := st.Gray[3]
	if d.unplugged() {
		nameC = st.Gray[1]
	}
	segs := []seg{
		{t: " " + padTo(label, labelW), c: st.Gray[1]},
		{t: theme.Glyph(state), c: st.Color(state), glyph: true},
		{t: " " + padTo(name, nameW) + "  ", c: nameC},
	}
	segs = append(segs, bar(st, percent(d.vol), barW, d.mute, sel)...)
	segs = append(segs, seg{t: padLeft(pct(percent(d.vol)), pctW), c: st.Gray[3]})
	if d.mute {
		segs = append(segs, seg{t: padLeft("muted", dbW), c: st.Color(theme.Off), glyph: true})
	} else {
		segs = append(segs, seg{t: padLeft(decibels(d.vol), dbW), c: st.Gray[1]})
	}
	return line(st, segs, iw, sel, nil)
}

// appsRow — кто сейчас звучит и кто пишет.
func (m model) appsRow(iw int) string {
	st := m.st
	segs := []seg{{t: " " + padTo("apps", labelW), c: st.Gray[1]}}
	play, rec := summary(m.snap.playback), summary(m.snap.record)
	if play == "" && rec == "" {
		segs = append(segs, seg{t: theme.GlyphInactive, c: st.Color(theme.Inactive)}, seg{t: " silent", c: st.Gray[1]})
	}
	for _, g := range []struct{ names, word string }{{play, "playing"}, {rec, "recording"}} {
		if g.names == "" {
			continue
		}
		if len(segs) > 1 {
			segs = append(segs, seg{t: "   "})
		}
		segs = append(segs, seg{t: theme.GlyphBusy, c: st.Color(theme.Busy)},
			seg{t: " " + g.names, c: st.Gray[3]}, seg{t: " " + g.word, c: st.Gray[1]})
	}
	return line(st, segs, iw, false, nil)
}

// inlineView — блок в рамке: «volume» в верхней линии, подсказки — по
// центру нижней. Под блоком — отступ.
func (m model) inlineView() string {
	st := m.st
	w := m.inlineWidth()
	iw := w - 2
	rows := m.inlineRows(iw)
	bottom, fits := bottomHints(st, m.hints(), iw)
	if m.help && !fits {
		grid := st.HintGrid(m.hints(), iw-2)
		rows = []string{""}
		for _, g := range grid {
			rows = append(rows, " "+g)
		}
		rows = append(rows, "")
	}
	top := st.FrameLine(1) + st.TabRow([]theme.Tab{{Name: "volume"}}, 0)
	top += st.FrameLine(iw - lipgloss.Width(top))
	return st.Panel(w, top, rows, st.FrameLabel(iw, bottom)) + theme.Gap()
}
