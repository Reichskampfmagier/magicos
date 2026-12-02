package theme

import (
	"strings"

	"charm.land/lipgloss/v2"
)

// Линии рамки. Сама рамка окна — Panel (panel.go).

// FrameLine — кусок линии рамки длиной n: им подписи в линии рамки
// добирают нужную ширину.
func (s Styles) FrameLine(n int) string {
	return s.frame().Render(strings.Repeat("─", max(n, 0)))
}

// AccentLine — линия длиной n цветом второго акцента (Accent2): например,
// между временем и датой.
func (s Styles) AccentLine(n int) string {
	return lipgloss.NewStyle().Foreground(s.Accent2).Render(strings.Repeat("─", max(n, 0)))
}

func (s Styles) frame() lipgloss.Style { return lipgloss.NewStyle().Foreground(s.Line) }
