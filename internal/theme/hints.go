package theme

import (
	"strings"

	"charm.land/lipgloss/v2"
)

// Подсказки клавиш — одинаково во всех утилитах: внизу окна строкой
// целиком, если влезают; иначе только «h help», и пока h зажата, все
// подсказки показываются сеткой на месте содержимого (HintGrid).

// HintsKey — подпись внизу окна вместо строки подсказок, которая не влезла.
const HintsKey = "h help"

// KeyHint — клавиша и что она делает: {"enter", "start"}.
type KeyHint struct{ Key, Do string }

// HintLine — подсказки одной строкой («enter start · a new · q quit»).
func HintLine(hints []KeyHint) string {
	var b strings.Builder
	for i, h := range hints {
		if i > 0 {
			b.WriteString(" · ")
		}
		b.WriteString(h.Key + " " + h.Do)
	}
	return b.String()
}

// HintBar — что написать внизу окна шириной w: все подсказки строкой,
// если влезают, иначе HintsKey. fits — влезли ли (если нет, утилита
// показывает сетку, пока зажата h).
func HintBar(hints []KeyHint, w int) (bar string, fits bool) {
	if line := HintLine(hints); lipgloss.Width(line) <= w {
		return line, true
	}
	return HintsKey, false
}

// HintGrid раскладывает подсказки по колонкам, сколько влезет в ширину w;
// идут сверху вниз, потом в следующую колонку. Возвращает строки сетки.
func (s Styles) HintGrid(hints []KeyHint, w int) []string {
	if len(hints) == 0 {
		return nil
	}
	const gap = 4
	keyW, doW := 0, 0
	for _, h := range hints {
		keyW = max(keyW, lipgloss.Width(h.Key))
		doW = max(doW, lipgloss.Width(h.Do))
	}
	cellW := keyW + 2 + doW
	cols := max(1, min((w+gap)/(cellW+gap), len(hints)))
	rows := (len(hints) + cols - 1) / cols
	// Если колонок больше, чем нужно для такого числа строк, — убираем лишние.
	cols = (len(hints) + rows - 1) / rows

	key := s.Row.Width(keyW + 2)
	do := s.Header.Width(doW)
	out := make([]string, rows)
	for r := range rows {
		var b strings.Builder
		for c := range cols {
			i := c*rows + r
			if i >= len(hints) {
				break
			}
			if c > 0 {
				b.WriteString(strings.Repeat(" ", gap))
			}
			b.WriteString(key.Render(hints[i].Key) + do.Render(hints[i].Do))
		}
		out[r] = b.String()
	}
	return out
}
