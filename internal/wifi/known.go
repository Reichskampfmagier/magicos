package wifi

import (
	"image/color"
	"sort"
	"strconv"
	"strings"
	"time"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/godbus/dbus/v5"

	"magicos/internal/theme"
)

// Вкладка known — известные сети: те, что iwd помнит (KnownNetwork).

// knownRow — строка вкладки known.
type knownRow struct {
	path       dbus.ObjectPath // KnownNetwork
	name, typ  string
	hidden     bool
	auto       bool
	last       time.Time
	net        dbus.ObjectPath // сеть вокруг с этим именем; "" — не в зоне
	dbm        int
	hasSignal  bool
	connected  bool
	connecting bool
}

// knownRows — известные сети: сначала те, к которым подключались
// позже, потом — ни разу не подключённые, по имени.
func knownRows(snap snapshot, s status) []knownRow {
	signal := map[dbus.ObjectPath]int{}
	for _, o := range snap.Ordered {
		signal[o.Path] = int(o.Signal) / 100
	}
	var rows []knownRow
	for _, k := range snap.Known {
		r := knownRow{path: k.Path, name: k.Name, typ: k.Type, hidden: k.Hidden, auto: k.AutoConnect, last: k.Last}
		if s.on() {
			for _, n := range snap.Networks {
				if n.Known == k.Path && n.Device == s.devPath {
					r.net = n.Path
					r.dbm, r.hasSignal = signal[n.Path]
					r.connected = n.Path == s.netPath && s.kind == kConnected
					r.connecting = n.Path == s.netPath && s.blinking() || n.Connected && !r.connected
				}
			}
		}
		rows = append(rows, r)
	}
	sort.Slice(rows, func(i, j int) bool {
		a, b := rows[i], rows[j]
		if !a.last.Equal(b.last) {
			return a.last.After(b.last)
		}
		return a.name < b.name
	})
	return rows
}

// ago — когда это было, коротко: «now», «5m ago», «3d ago».
func ago(now, t time.Time) string {
	if t.IsZero() {
		return "never"
	}
	d := now.Sub(t)
	n := func(unit time.Duration, s string) string { return strconv.Itoa(int(d/unit)) + s + " ago" }
	switch {
	case d < time.Minute:
		return "now"
	case d < time.Hour:
		return n(time.Minute, "m")
	case d < 24*time.Hour:
		return n(time.Hour, "h")
	case d < 60*24*time.Hour:
		return n(24*time.Hour, "d")
	case d < 365*24*time.Hour:
		return n(30*24*time.Hour, "mo")
	}
	return n(365*24*time.Hour, "y")
}

// knownSec — защита известной сети.
func knownSec(typ string) string {
	switch typ {
	case "psk":
		return "wpa"
	case "8021x":
		return "enterprise"
	}
	return typ // open, hotspot
}

// askText — вопрос у строки для действия с подтверждением.
var askText = map[string]string{"x": "forget?", "p": "show password?", "g": "show qr?"}

// menuItem — пункт меню действий: буква, которой он срабатывает, и что делает.
type menuItem struct{ key, do string }

// actionMenu — меню действий над известной сетью.
type actionMenu struct {
	path dbus.ObjectPath
	sel  int // выбранный пункт
}

// menuItems — что можно сделать с известной сетью r.
func menuItems(r knownRow) []menuItem {
	var it []menuItem
	switch {
	case r.connected || r.connecting:
		it = append(it, menuItem{"c", "disconnect"})
	case r.net != "":
		it = append(it, menuItem{"c", "connect"})
	}
	switch r.typ {
	case "psk":
		it = append(it, menuItem{"p", "password"}, menuItem{"g", "qr code"})
	case "open":
		it = append(it, menuItem{"g", "qr code"}) // пароля нет — только QR
	}
	auto := "autoconnect off"
	if !r.auto {
		auto = "autoconnect on"
	}
	return append(it, menuItem{"t", auto}, menuItem{"x", "forget"})
}

// knownLine — строка известной сети:
//
//	home-5g     ━━━━━ −54  ● wpa         auto on   now
//	cafe              —      wpa         auto off  3d ago
func knownLine(st theme.Styles, in listInput, r knownRow, nameW, w int, sel bool) string {
	state, glyph := theme.Inactive, " "
	switch {
	case r.connected:
		state, glyph = theme.Active, theme.GlyphActive
	case r.connecting:
		state, glyph = theme.Progress, theme.GlyphInactive
	case r.net != "": // в зоне, но не подключена — как известная в available
		state, glyph = theme.Paused, theme.GlyphInactive
	}
	var bg color.Color
	if state != theme.Inactive {
		bg = st.Tint[state]
	}
	g := seg{t: glyph, c: st.Color(state), glyph: true}
	if in.errs[r.path] != "" {
		g = seg{t: theme.GlyphError, c: st.Color(theme.Error), glyph: true}
	}
	name := ansi.Truncate(r.name, nameW, "…")
	segs := []seg{{t: " " + name + strings.Repeat(" ", nameW-lipgloss.Width(name)) + "  ", c: st.Gray[3]}}
	if r.hasSignal {
		segs = append(segs, miniBar(st, r.dbm)...)
		segs = append(segs, seg{t: " " + padLeft(strings.Replace(strconv.Itoa(r.dbm), "-", "−", 1), 3) + "  ", c: st.Gray[1]})
	} else {
		segs = append(segs, seg{t: strings.Repeat(" ", miniLen) + "   —  ", c: st.Gray[1]})
	}
	segs = append(segs, g, seg{t: " "})
	sec := knownSec(r.typ)
	if s := security(in.d.Security); r.connected && in.hasDiag && s != "" {
		sec = s // у подключённой — точно, из диагностики (wpa2, wpa3)
	}
	auto := "auto off"
	if r.auto {
		auto = "auto on "
	}
	segs = append(segs,
		seg{t: sec + strings.Repeat(" ", max(secW-lipgloss.Width(sec), 0)) + "  ", c: st.Gray[1]},
		seg{t: auto + "  ", c: st.Gray[1]},
		seg{t: ago(in.clock, r.last), c: st.Gray[1]})
	switch {
	case in.ask == r.path:
		// Вопрос у строки: подтверждает Enter (CLAUDE.md).
		segs = append(segs, seg{t: "  "}, seg{t: " " + askText[in.askAct] + " ", c: st.Color(theme.Error), bg: st.Tint[theme.Error], glyph: true})
	case in.errs[r.path] != "":
		segs = append(segs, seg{t: "  " + theme.GlyphError + " " + in.errs[r.path], c: st.Color(theme.Error)})
	}
	return line(st, segs, w, sel, bg)
}

// menuLines — меню действий под строкой: выбранный пункт — с курсором
// и ярче.
func menuLines(st theme.Styles, items []menuItem, cur, w int) []string {
	out := make([]string, len(items))
	for i, it := range items {
		mark, key, do := " ", st.Gray[2], st.Gray[1]
		var bg color.Color
		if i == cur {
			mark, key, do, bg = theme.GlyphCursor, st.Gray[3], st.Gray[3], st.Tint[theme.Inactive]
		}
		out[i] = line(st, []seg{
			{t: "     "}, {t: mark + " ", c: st.Gray[3]}, {t: it.key, c: key}, {t: "  " + it.do, c: do},
		}, w, false, bg)
	}
	return out
}
