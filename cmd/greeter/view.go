package main

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"magicos/internal/theme"
)

// Вид этапа 1: поле по центру экрана, под ним — почему не вошли, внизу —
// подсказки. Рамку как у neugier-guard, логотип и отсчёт автосна
// добавят следующие этапы.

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

// field — строка поля: подпись и набранное.
func (m model) field() string {
	st := m.st
	label := st.Dim.Render(m.label() + "  ")
	switch {
	case m.busy:
		return label + lipgloss.NewStyle().Foreground(st.Progress).Render(theme.GlyphProgress+" checking")
	case m.phase == askLogin:
		return label + st.Selected.Render(string(m.user)+theme.GlyphCaret)
	case m.visible:
		return label + st.Selected.Render(string(m.secret)+theme.GlyphCaret)
	}
	return label + st.Selected.Render(strings.Repeat(theme.GlyphSecret, min(len(m.secret), 32))+theme.GlyphCaret)
}

func (m model) hints() []theme.KeyHint {
	if m.phase == askPassword {
		return []theme.KeyHint{{Key: "enter", Do: "log in"}, {Key: "esc", Do: "other login"}}
	}
	return []theme.KeyHint{{Key: "enter", Do: "next"}, {Key: "esc", Do: "clear"}}
}

func (m model) render() string {
	w, h := m.size()
	st := m.st
	note := ""
	if m.note != "" {
		note = st.Error.Render(theme.GlyphError + " " + m.note)
	}
	block := lipgloss.JoinVertical(lipgloss.Left, m.field(), "", note)
	bar, _ := theme.HintBar(m.hints(), w)
	body := lipgloss.Place(w, max(h-1, 1), lipgloss.Center, lipgloss.Center, block)
	return body + "\n" + lipgloss.PlaceHorizontal(w, lipgloss.Center, st.Hint.Render(bar))
}
