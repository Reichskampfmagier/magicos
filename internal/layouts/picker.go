package layouts

import (
	"strconv"
	"strings"
	"time"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	tea "charm.land/bubbletea/v2"

	"magicos/internal/theme"
)

// PickRows — сколько строк видно в списке «add layout».
const PickRows = 8

// Picker — выбор раскладки для добавления: поле поиска и список найденного.
// Буквы — в поле, а не команды.
type Picker struct {
	Query  []rune
	Sel    int       // выбранная строка среди найденных
	Off    int       // первая видимая строка
	Picked time.Time // когда открыли: от этого мигает место ввода
}

// NewPicker — пустой поиск, открытый в момент now.
func NewPicker(now time.Time) *Picker { return &Picker{Picked: now} }

// Has — есть ли раскладка l в списке ls.
func Has(ls []Layout, l Layout) bool {
	for _, x := range ls {
		if x.ID() == l.ID() {
			return true
		}
	}
	return false
}

// Candidates — раскладки каталога cat для добавления: каких ещё нет в have
// и которые подходят под поиск.
func (p *Picker) Candidates(cat, have []Layout) []Layout {
	var out []Layout
	for _, l := range cat {
		if !Has(have, l) && l.Matches(string(p.Query)) {
			out = append(out, l)
		}
	}
	return out
}

// Key — клавиша в поиске; found — найденное сейчас. close — поиск закрыть
// (Esc или выбрали); picked — выбрана раскладка l (Enter).
func (p *Picker) Key(msg tea.KeyPressMsg, k string, found []Layout) (l Layout, picked, close bool) {
	switch k {
	case "esc":
		return l, false, true
	case "up":
		p.Sel = max(p.Sel-1, 0)
	case "down":
		p.Sel = min(p.Sel+1, max(len(found)-1, 0))
	case "enter":
		if len(found) == 0 {
			return l, false, false
		}
		return found[min(p.Sel, len(found)-1)], true, true
	default:
		if q, ok := theme.EditText(msg, p.Query, 40); ok {
			p.Query, p.Sel, p.Off = q, 0, 0
		}
		return l, false, false
	}
	// Видимое окно списка — вслед за выбором.
	if p.Sel < p.Off {
		p.Off = p.Sel
	}
	if p.Sel >= p.Off+PickRows {
		p.Off = p.Sel - PickRows + 1
	}
	return l, false, false
}

// Lines — поле поиска и найденное шириной w; now — время кадра.
func (p *Picker) Lines(st theme.Styles, now time.Time, w int, found []Layout) []string {
	caret := lipgloss.NewStyle().Foreground(st.Blink(now, p.Picked)).Render(theme.GlyphCaret)
	out := []string{"  " + st.Header.Render("find: ") + st.Selected.Render(string(p.Query)) + caret}
	if len(found) == 0 {
		return append(out, "  "+st.Dim.Render("nothing found"))
	}
	lw := LabelW(found)
	end := min(p.Off+PickRows, len(found))
	for i := p.Off; i < end; i++ {
		if i == p.Sel {
			out = append(out, Row(st, found[i], theme.Inactive, lw, w, true))
			continue
		}
		label := found[i].Label() + strings.Repeat(" ", max(lw-lipgloss.Width(found[i].Label()), 0))
		out = append(out, "    "+st.Row.Render(label)+"  "+st.Header.Render(found[i].Desc))
	}
	if more := len(found) - end; more > 0 {
		out = append(out, "    "+st.Dim.Render("+"+strconv.Itoa(more)+" more"))
	}
	return out
}

// LabelW — ширина короткой подписи («En») в списке ls.
func LabelW(ls []Layout) int {
	w := 2
	for _, l := range ls {
		w = max(w, lipgloss.Width(l.Label()))
	}
	return w
}

// Row — строка раскладки шириной w: глиф состояния, короткая подпись
// (шириной lw) и имя. Под курсором — фон до конца строки.
func Row(st theme.Styles, l Layout, state theme.State, lw, w int, cursor bool) string {
	label := l.Label() + strings.Repeat(" ", max(lw-lipgloss.Width(l.Label()), 0))
	if !cursor {
		return "  " + st.Glyph(state) + " " + st.Row.Render(label) + "  " + st.Header.Render(l.Desc)
	}
	hl := st.Highlight(state)
	r := st.Cursor.Render(theme.GlyphCursor) + hl.Render(" ") + st.GlyphOn(state) +
		hl.Render(" "+label+"  ") + hl.Foreground(st.Gray[1]).Render(l.Desc)
	r = ansi.Truncate(r, w, "…")
	return r + hl.Render(strings.Repeat(" ", max(w-lipgloss.Width(r), 0)))
}
