package main

import (
	"image/color"
	"math"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"magicos/internal/theme"
)

// Общее у строчного вида и окна: строка из кусков, полоска громкости,
// переключатель « muted │ on », подсказки.

// seg — кусок строки своим цветом.
type seg struct {
	t     string
	c     color.Color
	glyph bool        // свой цвет и в выбранной строке (глиф состояния, полоска)
	bg    color.Color // свой фон; nil — фон строки
	bold  bool
}

// line — строка шириной ровно w из кусков. Выбранная — тёмным по светлому
// (как в wifi), только глифы и полоски — своим цветом.
func line(st theme.Styles, segs []seg, w int, selected bool, bg color.Color) string {
	if selected {
		bg = st.Gray[3]
	}
	var b strings.Builder
	used := 0
	for _, s := range segs {
		if used >= w {
			break
		}
		t := ansi.Truncate(s.t, w-used, "…")
		used += lipgloss.Width(t)
		style := lipgloss.NewStyle().Foreground(s.c).Bold(s.bold)
		switch {
		case s.bg != nil:
			style = style.Background(s.bg)
		case bg != nil:
			style = style.Background(bg)
		}
		if selected && !s.glyph {
			style = style.Foreground(st.Bg)
		}
		b.WriteString(style.Render(t))
	}
	fill := strings.Repeat(" ", max(w-used, 0))
	if bg != nil {
		fill = lipgloss.NewStyle().Background(bg).Render(fill)
	}
	return b.String() + fill
}

// padTo — текст t, дополненный пробелами до ширины n (или обрезанный).
func padTo(t string, n int) string {
	t = ansi.Truncate(t, n, "…")
	return t + strings.Repeat(" ", max(n-lipgloss.Width(t), 0))
}

// col — колонка таблицы шириной n: текст и хотя бы пробел после него,
// даже если текст обрезан.
func col(t string, n int) string { return padTo(t, max(n-1, 0)) + " " }

// padLeft — текст t, прижатый вправо в ширине n.
func padLeft(t string, n int) string {
	t = ansi.Truncate(t, n, "…")
	return strings.Repeat(" ", max(n-lipgloss.Width(t), 0)) + t
}

// fg — стиль цвета c.
func fg(c color.Color) lipgloss.Style { return lipgloss.NewStyle().Foreground(c) }

// bar — полоска громкости шириной w знаков на шкале 0…MaxPercent, с
// чертой на 100 %. Выключенный звук — тусклой полоской. В выбранной
// строке — тёмным по светлому.
func bar(st theme.Styles, p, w int, muted, selected bool) []seg {
	if w <= 0 {
		return nil
	}
	lit := int(math.Round(float64(min(p, MaxPercent)) / MaxPercent * float64(w)))
	if p > 0 {
		lit = max(lit, 1) // чуть-чуть — тоже видно
	}
	tick := int(math.Round(100.0 / MaxPercent * float64(w)))
	on, off, mark := st.Gray[2], st.MeterOff, st.Gray[1]
	if muted {
		on = st.Gray[0]
	}
	if selected {
		on, off, mark = st.Bg, st.Gray[2], st.Bg
		if muted {
			on = st.Gray[1]
		}
	}
	var out []seg
	for i := range w {
		switch {
		case i == tick && i > 0:
			out = append(out, seg{t: "│", c: mark, glyph: true})
		case i < lit:
			out = append(out, seg{t: theme.GlyphMeter, c: on, glyph: true})
		default:
			out = append(out, seg{t: theme.GlyphMeter, c: off, glyph: true})
		}
	}
	return out
}

// muteSwitch — « muted │ on » на фоне bg: текущее положение залито цветом
// состояния (выключено — красным, включено — зелёным), текст тёмный.
func muteSwitch(st theme.Styles, muted bool, bg color.Color) string {
	plain := func(c color.Color) lipgloss.Style { return lipgloss.NewStyle().Foreground(c).Background(bg) }
	filled := func(c color.Color) lipgloss.Style {
		return lipgloss.NewStyle().Foreground(st.Bg).Background(c).Bold(true)
	}
	offS, onS := plain(st.Gray[1]), plain(st.Gray[1])
	if muted {
		offS = filled(st.Color(theme.Off))
	} else {
		onS = filled(st.Color(theme.Active))
	}
	return offS.Render(" muted ") + plain(st.Gray[0]).Render("│") + onS.Render(" on ")
}

// hintLine — подсказки для нижней линии: клавиша ярче, действие тише.
func hintLine(st theme.Styles, hints []theme.KeyHint) string {
	key, do, sep := fg(st.Gray[2]), fg(st.Gray[1]), fg(st.Gray[0])
	var b strings.Builder
	for i, h := range hints {
		if i > 0 {
			b.WriteString(sep.Render(" · "))
		}
		b.WriteString(key.Render(h.Key) + do.Render(" "+h.Do))
	}
	return b.String()
}

// bottomHints — что написать в нижней линии шириной w: подсказки целиком,
// если влезают, иначе «h help». fits — влезли.
func bottomHints(st theme.Styles, hints []theme.KeyHint, w int) (string, bool) {
	bar, fits := theme.HintBar(hints, w-2)
	if fits {
		return " " + hintLine(st, hints) + " ", true
	}
	return " " + fg(st.Gray[1]).Render(bar) + " ", false
}

// menuBox — меню в рамке шириной w и высотой не больше maxRows с
// заголовком title: пункты с клавишей, глифом, подписью и пояснением;
// выбранный — тёмным по светлому. Не влезают все — видны те, что вокруг
// выбранного.
func menuBox(st theme.Styles, title string, items []menuItem, sel, w, maxRows int) []string {
	w = max(w, 12)
	iw := w - 2
	labelW := 0
	for _, it := range items {
		labelW = max(labelW, lipgloss.Width(it.label))
	}
	labelW = min(labelW+2, max(iw-4-18, 8))
	title = ansi.Truncate(title, max(iw-3, 0), "…")
	out := []string{fg(st.Line).Render("┌─") + fg(st.Gray[3]).Render(" "+title+" ") +
		st.FrameLine(iw-lipgloss.Width(title)-3) + fg(st.Line).Render("┐")}
	first, n := 0, len(items)
	if fit := max(maxRows-2, 1); n > fit {
		first, n = min(max(sel-fit/2, 0), len(items)-fit), fit
	}
	for i := first; i < first+n; i++ {
		it := items[i]
		text, note := st.Gray[3], st.Gray[1]
		if it.dim {
			text, note = st.Gray[1], st.Gray[0]
		}
		glyph := theme.Glyph(it.state)
		gc := st.Color(it.state)
		if it.dim && it.state == theme.Inactive {
			gc = st.Gray[0]
		}
		segs := []seg{
			{t: " " + padTo(it.key, 2), c: st.Gray[1]},
			{t: glyph, c: gc, glyph: true},
			{t: " " + col(it.label, labelW), c: text},
			{t: it.note, c: note},
		}
		out = append(out, fg(st.Line).Render("│")+line(st, segs, iw, i == sel, nil)+fg(st.Line).Render("│"))
	}
	out = append(out, fg(st.Line).Render("└"+strings.Repeat("─", iw)+"┘"))
	return out
}

// menuTitle — заголовок меню.
func (m model) menuTitle() string {
	switch m.menu.kind {
	case menuDevice:
		if m.menu.stream >= 0 {
			if m.menu.out {
				return "move to output"
			}
			return "move to input"
		}
		if m.menu.out {
			return "output device"
		}
		return "input device"
	case menuPort:
		return "port"
	case menuProfile:
		return "profile"
	}
	return "remember per app"
}

// ── подсказки ─────────────────────────────────────────────────────────

func (m model) hints() []theme.KeyHint {
	quit := theme.KeyHint{Key: "q", Do: "quit"}
	switch {
	case m.ask != "":
		return []theme.KeyHint{{Key: "enter", Do: "reset"}, {Key: "esc", Do: "cancel"}}
	case m.balance:
		return []theme.KeyHint{{Key: "←→", Do: "balance"}, {Key: "c", Do: "center"}, {Key: "enter", Do: "done"}}
	case m.menu != nil:
		return m.menuHints()
	case !m.window:
		return []theme.KeyHint{{Key: "↑↓", Do: "row"}, {Key: "+−", Do: "volume"}, {Key: "m", Do: "mute"},
			{Key: "enter", Do: "device"}, quit}
	}
	var h []theme.KeyHint
	volume := theme.KeyHint{Key: "+−", Do: "volume"}
	switch {
	case m.tab == tabApps:
		if _, ok := m.shownStream(); ok {
			h = append(h, theme.KeyHint{Key: "enter", Do: "move to"}, theme.KeyHint{Key: "m", Do: "mute"}, volume)
			if _, ok := m.balanceTarget(); ok {
				h = append(h, theme.KeyHint{Key: "b", Do: "balance"})
			}
			h = append(h, theme.KeyHint{Key: "r", Do: "reset"})
		}
		h = append(h, theme.KeyHint{Key: "f", Do: "settings"})
		other := "recording"
		if m.sub[tabApps] == subRecording {
			other = "playback"
		}
		h = append(h, theme.KeyHint{Key: "tab", Do: other})
	case m.tab == tabCard:
		if m.sub[tabCard] == subCards {
			if _, ok := m.shownCard(); ok {
				h = append(h, theme.KeyHint{Key: "enter", Do: "profile"})
			}
			h = append(h, theme.KeyHint{Key: "tab", Do: "profiles"})
		} else {
			if c, p, ok := m.shownProfile(); ok && p.name != c.active {
				h = append(h, theme.KeyHint{Key: "enter", Do: "set profile"})
			}
			h = append(h, theme.KeyHint{Key: "tab", Do: "cards"})
		}
	default:
		if m.tab == tabIn {
			volume.Do = "gain"
		}
		h = append(h, theme.KeyHint{Key: "enter", Do: "set default"}, theme.KeyHint{Key: "m", Do: "mute"}, volume)
		if _, ok := m.balanceTarget(); ok {
			h = append(h, theme.KeyHint{Key: "b", Do: "balance"})
		}
		if d, ok := m.shownDevice(); ok && len(d.ports) > 1 {
			h = append(h, theme.KeyHint{Key: "f", Do: "port"})
		}
		if m.tab == tabIn {
			h = append(h, theme.KeyHint{Key: "v", Do: "view"})
		}
	}
	return append(h, theme.KeyHint{Key: "←→", Do: "tabs"}, quit)
}

func (m model) menuHints() []theme.KeyHint {
	items := m.menuItems()
	if m.menu.kind == menuRestore {
		return []theme.KeyHint{{Key: "v", Do: "volume"}, {Key: "o", Do: "output"}, {Key: "esc", Do: "close"}}
	}
	h := []theme.KeyHint{{Key: "↑↓", Do: "select"}}
	if n := min(len(items), 9); n > 1 {
		h = append(h, theme.KeyHint{Key: "1–" + string(rune('0'+n)), Do: "pick"})
	}
	verb := "set default"
	switch {
	case m.menu.kind == menuDevice && m.menu.stream >= 0:
		verb = "move"
	case m.menu.kind == menuPort:
		verb = "set port"
	case m.menu.kind == menuProfile:
		verb = "set profile"
	}
	return append(h, theme.KeyHint{Key: "enter", Do: verb}, theme.KeyHint{Key: "backspace", Do: "back"})
}

// ── View ──────────────────────────────────────────────────────────────

func (m model) View() tea.View {
	var v tea.View
	switch {
	case m.quit:
		v = tea.NewView("") // пустой кадр — строчный вид стирается
	case !m.loaded && m.loadErr == "":
		v = tea.NewView("") // снимок придёт через миг
	case m.window:
		v = tea.NewView(m.windowView())
	default:
		v = tea.NewView(m.inlineView())
	}
	v.AltScreen = m.window                  // окно — целиком наше
	v.KeyboardEnhancements = theme.Keyboard // клавиши на любой раскладке
	return v
}
