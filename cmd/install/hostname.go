package main

import (
	"strings"
	"time"
	"unicode"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"magicos/internal/theme"
)

// Пункт hostname — имя компьютера в сети. Справа:
//
//	 hostname  ● magicos
//
//	 name of this computer in the network
//	 ┌──────────────────────────────────┐
//	 │ name      laptop▏                │
//	 └──────────────────────────────────┘
//	 small latin letters, digits and -
//
// Enter (или →) на пункте — поле с нынешним именем. Буквы в поле — просто
// буквы, заглавные становятся строчными. Enter — сохранить, Esc — вернуть
// как было. Сохранить пустое поле — имя по умолчанию, magicos.

const (
	hostDefault = "magicos"
	hostMax     = 63 // длиннее имя в сети быть не может
)

// hostForm — поле имени компьютера.
type hostForm struct {
	text   []rune
	picked time.Time // когда открыли: от этого мигает место ввода
	err    string
}

// open — открыть поле с именем name.
func (f *hostForm) open(name string, now time.Time) {
	f.text, f.picked, f.err = []rune(name), now, ""
}

// checkHost — что не так с именем; "" — подходит.
func checkHost(s string) string {
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-') {
			return "only latin letters, digits and -"
		}
	}
	if strings.HasPrefix(s, "-") || strings.HasSuffix(s, "-") {
		return "no - at the start or the end"
	}
	return ""
}

// hostKey — клавиша в поле имени.
func (m model) hostKey(msg tea.KeyPressMsg, k string) (tea.Model, tea.Cmd) {
	f := &m.host
	switch k {
	case "esc":
		m.inside, f.err = false, "" // как было
		return m, nil
	case "enter":
		name := string(f.text)
		if name == "" {
			name = hostDefault // пустое — по умолчанию
		}
		if f.err = checkHost(name); f.err != "" {
			return m, nil
		}
		m.value[itemHostname], m.inside = name, false
		return m, nil
	}
	if msg.Text != "" {
		msg.Text = strings.Map(unicode.ToLower, msg.Text)
	}
	if t, ok := theme.EditText(msg, f.text, hostMax); ok {
		f.text, f.err = t, ""
	}
	return m, nil
}

// hostLines — правая часть у hostname шириной w.
func (m model) hostLines(w int) []string {
	st, f := m.st, &m.host
	out := m.itemHead(itemHostname, w)
	if !m.inside {
		return out
	}
	line := lipgloss.NewStyle().Foreground(st.Line)
	in := max(min(w-4, 40), 16) // нутро поля
	shown := string(f.text)
	room := in - 2 - 10 - 1
	if r := []rune(shown); len(r) > room {
		shown = "…" + string(r[len(r)-room+1:]) // длинное — видно конец, где печатают
	}
	body := " " + st.Selected.Render(pad("name", 10)+shown) +
		lipgloss.NewStyle().Foreground(st.Blink(m.now, f.picked)).Render(theme.GlyphCaret)
	note := st.Dim.Render(trunc("small latin letters, digits and -", w-2))
	if f.err != "" {
		note = st.Error.Render(trunc(theme.GlyphError+" "+f.err, w-2))
	}
	return append(out,
		" "+line.Render("┌"+strings.Repeat("─", in)+"┐"),
		" "+line.Render("│")+pad(body, in)+line.Render("│"),
		" "+line.Render("└"+strings.Repeat("─", in)+"┘"),
		" "+note,
	)
}

// hostHints — подсказки клавиш в поле имени.
func (m model) hostHints() []theme.KeyHint {
	return []theme.KeyHint{{Key: "enter", Do: "save"}, {Key: "esc", Do: "cancel"}}
}
