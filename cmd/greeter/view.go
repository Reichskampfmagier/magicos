package main

import (
	"fmt"
	"image/color"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"magicos/internal/logo"
	"magicos/internal/theme"
)

// Сверху — логотип MagicOS, как у установщика (internal/logo); когда экран
// входа появился, по нему один раз пробегает блик. Под логотипом — поле
// входа.
//
// Поле входа — как меню авторизации neugier-guard (GuardMenu.qml), только
// в терминале: три строки в рамке по центру экрана.
//
//	┌─ magicbox ──────────────────────────── ◌ sleep 24 s ─┬──────┬──────────┐
//	│  login  anna▏                                        │  US  │  ○ caps  │
//	└─ enter next · esc clear ─────────────────────────────┴──────┴──────────┘
//
//   - Слева в верхней линии — имя компьютера, как «magicbox login:» в
//     консоли.
//   - Справа в верхней линии над полем — время до автосна, если он
//     включён и в системе никого нет: «◌ sleep 24 s», оранжевым ровно.
//     Рамка — всегда серая, без эффектов.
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
	top := m.top(fw, cw)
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

// top — верхняя линия: имя компьютера и время до автосна над полем
// (ширина fw), стыки ячеек (ширины cw). Сама линия — всегда серая.
func (m model) top(fw int, cw []int) string {
	st := m.st
	line := func(s string) string { return fg(st.Line).Render(s) }
	label := ""
	if m.sleepOK {
		left := max(time.UnixMilli(m.sleep.SleepAt).Sub(m.now), 0)
		secs := int((left + time.Second - 1) / time.Second)
		label = fmt.Sprintf(" %s sleep %d s ", theme.GlyphProgress, secs)
	}
	title := ""
	if m.host != "" {
		title = " " + m.host + " "
	}
	// Не помещается — сначала без времени до сна, потом и без имени.
	room := func() int { return fw - 2 - len([]rune(title)) - len([]rune(label)) }
	if room() < 1 {
		label = ""
	}
	if room() < 1 {
		title = ""
	}
	b := line("┌─") + fg(st.Gray[2]).Render(title) + line(strings.Repeat("─", max(room(), 0)))
	b += fg(st.Progress).Render(label) + line("─")
	for _, c := range cw {
		b += line("┬" + strings.Repeat("─", c))
	}
	return b + line("┐")
}

// Над рамкой — логотип, как у установщика: под ним тусклая линия
// второго акцента, потом рамка.
const (
	boxH     = 3 // строк в рамке
	belowLog = 5 // строк между логотипом и рамкой: пусто, линия, два пустых и запас
)

// logoRoom — место под логотип: всё, что осталось от рамки и отступов.
func (m model) logoRoom() (int, int) {
	w, h := m.size()
	return w - 4, h - boxH - belowLog - 1
}

// logoSpec — картинка логотипа под нынешний экран. ok — логотип картинка.
func (m model) logoSpec() (theme.PicSpec, bool) {
	w, h := m.logoRoom()
	return logo.Spec(m.st, m.cw, m.ch, w, h)
}

func (m model) render() string {
	if !m.revealed {
		return "" // экран целиком — когда готов логотип (revealWait)
	}
	w, h := m.size()
	st := m.st
	bw := min(boxW, w)
	var lines []string
	if gw, gh := m.logoRoom(); gh >= 1 {
		lg := logo.Lines(m.logo, st, m.cw, m.ch, gw, gh)
		if f, ok := m.shineFrame(); ok { // идёт блик: кадр вместо неподвижного
			lg = logo.Placeholders(m.logo, f.Key, f.Cols, f.Rows)
		}
		width := 0
		for _, l := range lg {
			width = max(width, lipgloss.Width(l))
		}
		line := fg(st.Faint(st.Accent2)).Render(strings.Repeat("─", min(w-4, max(width+8, bw))))
		lines = append(lg, "", line, "", "")
	}
	lines = append(lines, m.box(bw)...)
	for i := range lines {
		lines[i] = lipgloss.PlaceHorizontal(w, lipgloss.Center, lines[i])
	}
	return lipgloss.PlaceVertical(h, lipgloss.Center, strings.Join(lines, "\n"))
}
