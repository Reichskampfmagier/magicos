package main

import (
	"time"

	tea "charm.land/bubbletea/v2"

	"magicos/internal/clock"
	"magicos/internal/theme"
)

// naming — ввод имени (n). Enter сохраняет, Esc отменяет; пустое имя при
// сохранении удаляется. У событий календаря имя обязательно (пустое не
// сохраняется), а у нового события id 0 и at — его время: оно уходит в
// службу только вместе с именем. Правка текста — общая, theme.EditText.
type naming struct {
	on   bool
	id   uint32
	text []rune
	at   time.Time // новое событие календаря: когда

	picked time.Time // когда открыли поле: место ввода коротко гаснет
}

// nameKey — клавиши, пока вводится имя. Буквы берутся такими, какие
// напечатаны (в русской раскладке — русские).
func (m model) nameKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	id := m.name.id
	switch theme.Key(msg) {
	case "esc":
		m.name = naming{}
	case "enter":
		if m.scr == scrCalendar {
			return m.saveEventName()
		}
		name := string(m.name.text)
		m.name = naming{}
		mm, cmd := m.repaint()
		return mm, tea.Batch(cmd, m.act(m.renameOn(id, name)))
	default:
		m.name.text, _ = theme.EditText(msg, m.name.text, clock.MaxName)
	}
	return m.repaint()
}
