package main

import (
	"fmt"
	"image/color"
	"math"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"magicos/internal/theme"
)

// Поле входа — как меню авторизации neugier-guard (GuardMenu.qml), только
// в терминале: три строки в рамке по центру экрана.
//
//	┌─ magicbox ━━━━━━━━━━━━━━━━━━━━━━━━──── ◌ sleep 24 s ─┬──────┬──────────┐
//	│  login  anna▏                                        │  US  │  ○ caps  │
//	└─ enter next · esc clear ─────────────────────────────┴──────┴──────────┘
//
//   - Слева в верхней линии — имя компьютера, как «magicbox login:» в
//     консоли.
//   - Верхняя линия — отсчёт автосна, если он включён и в системе никого
//     нет: выгорает справа налево и мигает (идёт процесс), в последние 10
//     секунд — чаще; справа над полем — «◌ sleep 24 s». Сон сейчас
//     запрещён (идёт обновление) — то же оранжевым ровно (остановлено).
//     Автосна нет — линия просто серая.
//   - Поле: подпись (login, password) и набранное; пароль — звёздочка на
//     знак. Место ввода коротко гаснет раз в секунду и сразу, когда поле
//     стало просить другое.
//   - Справа — ячейки: раскладка и Caps Lock (включён — оранжевый ▲).
//   - Вместо поля: ◌ checking (мигает), ! login incorrect или сообщение
//     PAM — пока не начали набирать снова.
//   - Подсказки клавиш — в нижней линии слева.

const (
	boxW     = 76 // ширина рамки, как у меню neugier-guard
	cellPad  = 2  // пробелов по бокам ячейки
	maxStars = 32 // больше звёздочек не показываем: не наехать на ячейки
)

func (m model) View() tea.View {
	v := tea.NewView(m.render())
	v.AltScreen = true                      // на весь экран
	v.KeyboardEnhancements = theme.Keyboard // клавиши на любой раскладке
	return v
}

func (m model) size() (int, int) {
	if m.width <= 0 || m.height <= 0 {
		return 80, 24
	}
	return m.width, m.height
}

// label — что просит поле.
func (m model) label() string {
	switch {
	case m.phase == askLogin:
		return "login"
	case m.visible && m.prompt != "":
		return m.prompt
	}
	return "password"
}

func fg(c color.Color) lipgloss.Style { return lipgloss.NewStyle().Foreground(c) }

// field — строка поля после подписи: набранное или состояние вместо него.
func (m model) field() string {
	st := m.st.Pulse(m.now)
	switch {
	case m.busy:
		return fg(st.Progress).Render(theme.GlyphProgress + " checking")
	case m.note != "" && m.phase == askLogin && len(m.user) == 0:
		return st.Error.Render(theme.GlyphError + " " + m.note)
	}
	text := string(m.user)
	if m.phase == askPassword {
		text = string(m.secret)
		if !m.visible {
			text = strings.Repeat(theme.GlyphSecret, min(len(m.secret), maxStars))
		}
	}
	caret := " "
	if theme.BlinkOn(m.now, m.picked) {
		caret = theme.GlyphCaret
	}
	return st.Selected.Render(text) + fg(st.Gray[3]).Render(caret)
}

// cells — ячейки справа.
func (m model) cells() []string {
	st := m.st
	caps := fg(st.Gray[1]).Render(theme.GlyphInactive + " caps")
	if m.caps {
		caps = fg(st.Progress).Render(theme.GlyphCheck + " CAPS")
	}
	return []string{fg(st.Gray[2]).Render(m.layout), caps}
}

func (m model) hints() []theme.KeyHint {
	switch {
	case m.busy:
		return nil
	case m.phase == askPassword:
		return []theme.KeyHint{{Key: "enter", Do: "log in"}, {Key: "esc", Do: "other login"}}
	}
	return []theme.KeyHint{{Key: "enter", Do: "next"}, {Key: "esc", Do: "clear"}}
}

// hintText — подсказки для нижней линии: клавиша ярче, что делает — тусклее.
func (m model) hintText() string {
	st := m.st
	var b strings.Builder
	for i, h := range m.hints() {
		if i > 0 {
			b.WriteString(fg(st.Gray[0]).Render(" · "))
		}
		b.WriteString(fg(st.Gray[2]).Render(h.Key) + fg(st.Gray[1]).Render(" "+h.Do))
	}
	if b.Len() == 0 {
		return ""
	}
	return " " + b.String() + " "
}

// box — рамка поля шириной w: три строки.
func (m model) box(w int) []string {
	st := m.st
	line := func(s string) string { return fg(st.Line).Render(s) }
	inner := w - 2

	// Ячейки — пока помещаются рядом с полем.
	cells := m.cells()
	label := fg(st.Gray[1]).Render(m.label() + "  ")
	for len(cells) > 0 {
		used := 0
		for _, c := range cells {
			used += lipgloss.Width(c) + 2*cellPad + 1
		}
		if inner-used >= 2+lipgloss.Width(label)+maxStars/2 {
			break
		}
		cells = cells[:len(cells)-1]
	}
	cw := make([]int, len(cells))
	fw := inner // ширина места поля
	for i, c := range cells {
		cw[i] = lipgloss.Width(c) + 2*cellPad
		fw -= cw[i] + 1
	}

	// fit — текст s в линии шириной n: обрезан и добит линией или пробелами.
	fit := func(s string, n int, pad string) string {
		s = ansi.Truncate(s, n, "…")
		return s + line(strings.Repeat(pad, max(n-lipgloss.Width(s), 0)))
	}
	top := m.top(w, fw, cw)
	mid, bot := line("│")+fit("  "+label+m.field(), fw, " "), line("└")
	if h := m.hintText(); h != "" {
		bot += fit(line("─")+h, fw, "─")
	} else {
		bot += line(strings.Repeat("─", fw))
	}
	for i, c := range cells {
		pad := strings.Repeat(" ", cellPad)
		mid += line("│") + pad + c + pad
		bot += line("┴" + strings.Repeat("─", cw[i]))
	}
	return []string{top, mid + line("│"), bot + line("┘")}
}

// piece — кусок линии и его цвет; line — это линия рамки (её красит отсчёт).
type piece struct {
	text string
	c    color.Color
	line bool
}

// top — верхняя линия шириной w: имя компьютера и отсчёт автосна над
// полем (ширина fw), стыки ячеек (ширины cw).
func (m model) top(w, fw int, cw []int) string {
	st := m.st
	var label piece
	frac, burn, on := 0.0, st.Line, false
	if m.sleepOK {
		left := max(time.UnixMilli(m.sleep.SleepAt).Sub(m.now), 0)
		secs := int((left + time.Second - 1) / time.Second)
		frac = min(float64(left)/float64(time.Duration(m.sleep.After)*time.Millisecond), 1)
		half := theme.ProgressHalf
		if secs <= 10 {
			half = theme.AlertHalf
		}
		burn, on = st.Progress, m.now.UnixMilli()/half.Milliseconds()%2 == 0
		if m.sleep.Held { // сон запрещён: стоит на месте, ровно
			burn, on = st.Paused, true
		}
		label = piece{fmt.Sprintf(" %s sleep %d s ", theme.GlyphProgress, secs), burn, false}
	}
	title := piece{" " + m.host + " ", st.Gray[2], false}
	if m.host == "" {
		title.text = ""
	}
	// Не помещается — сначала без отсчёта, потом и без имени.
	room := func() int { return fw - 2 - len([]rune(title.text)) - len([]rune(label.text)) }
	if room() < 1 {
		label.text = ""
	}
	if room() < 1 {
		title.text = ""
	}
	l := func(s string) piece { return piece{s, st.Line, true} }
	runs := []piece{l("┌"), l("─"), title, l(strings.Repeat("─", max(room(), 0))), label, l("─")}
	for _, c := range cw {
		runs = append(runs, l("┬"+strings.Repeat("─", c)))
	}
	runs = append(runs, l("┐"))

	// Отсчёт: первые n знаков линии после угла — цветом отсчёта.
	n := int(math.Round(float64(w-2) * frac))
	var b strings.Builder
	pos := 0
	for _, r := range runs {
		for _, ch := range r.text {
			c := r.c
			if r.line && on && pos >= 1 && pos <= n {
				c = burn
				if ch == '─' {
					ch = '━' // отсчёт — толще линии
				}
			}
			b.WriteString(fg(c).Render(string(ch)))
			pos++
		}
	}
	return b.String()
}

func (m model) render() string {
	w, h := m.size()
	bw := min(boxW, w)
	block := strings.Join(m.box(bw), "\n")
	return lipgloss.Place(w, h, lipgloss.Center, lipgloss.Center, block)
}
