package main

import (
	"fmt"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"magicos/internal/clock"
	"magicos/internal/theme"
)

// Настройки часов: F на экране времени. Пункты: подъём, отбой, показывать
// ли время сна, показывать ли световой день, громкость сигнала. ↑/↓ — пункт.
//
//   - Подъём и отбой: Enter — править время на табло (←/→ — часы или
//     минуты, ↑/↓ и цифры — значение, Enter — сохранить, Esc — отмена).
//   - Сон: Enter, ←/→ — включить или выключить (сразу сохраняется).
//     Выключенный сон не закрашивается на шкале суток и не пишется справа
//     сверху.
//   - Световой день: так же. Выключенный не закрашивается на шкале.
//   - Компактный режим: так же — открывать ли окно сразу в нём (D на
//     экране времени включает его и без этого).
//   - Громкость: ←/→ — тише или громче на экране, Enter — сохранить и
//     послушать.
//
// F — сохранить громкость и закрыть, Esc — закрыть, не сохраняя того, что
// не сохранил Enter. Время сна живёт в службе clockd, как и громкость.

// Пункты настроек сверху вниз.
const (
	setWake = iota
	setBed
	setSleep
	setDaylight
	setCompact
	setVolume
	nSettings
)

var settingNames = [nSettings]string{"wake up", "bed time", "sleep", "daylight", "open in compact", "alert volume"}

// settings — что показывает окно настроек.
type settings struct {
	on  bool
	sel int    // выбранный пункт
	vol int    // громкость на экране, %; в службу уходит по Enter или F
	ed  editor // правка времени подъёма или отбоя
}

// openSettings — F: открыть настройки с тем, что сейчас в службе.
func (m model) openSettings() (tea.Model, tea.Cmd) {
	if m.client == nil {
		return m, nil
	}
	m.set = settings{on: true, vol: m.volume}
	m.actErr = ""
	return m.repaint()
}

// settingsKey — клавиши, пока открыты настройки.
func (m model) settingsKey(k string) (tea.Model, tea.Cmd) {
	if m.set.ed.on {
		return m.sleepEditKey(k)
	}
	switch k {
	case "up":
		m.set.sel = max(m.set.sel-1, 0)
		return m.repaint()
	case "down":
		m.set.sel = min(m.set.sel+1, nSettings-1)
		return m.repaint()
	case "f":
		m.set.on = false
		save := m.saveVolume(false)
		mm, paint := m.repaint()
		return mm, tea.Batch(save, paint)
	case "esc":
		m.set.on = false
		return m.repaint()
	}
	switch m.set.sel {
	case setWake, setBed:
		if k == "enter" {
			at := m.sleep.Wake
			if m.set.sel == setBed {
				at = m.sleep.Bed
			}
			m.set.ed = newEditor(0, []int{int(at) / 60, int(at) % 60}, []int{23, 59}, 0)
			return m.repaint()
		}
	case setSleep, setDaylight, setCompact:
		on := m.sleep.On
		switch m.set.sel {
		case setDaylight:
			on = m.daylight
		case setCompact:
			on = m.compactDef
		}
		switch k {
		case "enter":
			on = !on
		case "left":
			on = false
		case "right":
			on = true
		default:
			return m, nil
		}
		switch m.set.sel {
		case setDaylight:
			return m, m.act(func(c *clock.Client) (uint32, error) { return 0, c.SetDaylight(on) })
		case setCompact:
			return m, m.act(func(c *clock.Client) (uint32, error) { return 0, c.SetCompact(on) })
		}
		x := m.sleep
		x.On = on
		return m, m.saveSleep(x)
	case setVolume:
		switch k {
		case "left":
			m.set.vol = max(m.set.vol-VolumeStep, 0)
			return m.repaint()
		case "right":
			m.set.vol = min(m.set.vol+VolumeStep, 100)
			return m.repaint()
		case "enter":
			return m, m.saveVolume(true)
		}
	}
	return m, nil
}

// sleepEditKey — клавиши, пока правится время подъёма или отбоя.
func (m model) sleepEditKey(k string) (tea.Model, tea.Cmd) {
	e := &m.set.ed
	switch {
	case k == "left":
		e.move(-1)
	case k == "right":
		e.move(1)
	case k == "up":
		e.step(1)
	case k == "down":
		e.step(-1)
	case len(k) == 1 && k[0] >= '0' && k[0] <= '9':
		e.digit(int(k[0] - '0'))
	case k == "esc" || k == "backspace":
		m.set.ed = editor{}
	case k == "enter":
		at := int32(e.v[0]*60 + e.v[1])
		x := m.sleep
		if m.set.sel == setBed {
			x.Bed = at
		} else {
			x.Wake = at
		}
		m.set.ed = editor{}
		mm, paint := m.repaint()
		return mm, tea.Batch(m.saveSleep(x), paint)
	default:
		return m, nil
	}
	return m.repaint()
}

// saveSleep — отдать время сна службе.
func (m model) saveSleep(x clock.Sleep) tea.Cmd {
	return m.act(func(c *clock.Client) (uint32, error) { return 0, c.SetSleep(x) })
}

// saveVolume — отдать громкость с экрана службе; listen — сразу сыграть
// пробу.
func (m model) saveVolume(listen bool) tea.Cmd {
	c, p := m.client, m.set.vol
	if c == nil {
		return nil
	}
	if !listen {
		return m.act(func(c *clock.Client) (uint32, error) { return 0, c.SetVolume(p) })
	}
	return func() tea.Msg {
		if err := c.SetVolume(p); err != nil {
			return volSetMsg{err}
		}
		return volSetMsg{c.PreviewVolume(p)}
	}
}

// settingsHints — подсказки настроек: что делают клавиши на выбранном пункте.
func (m model) settingsHints() []theme.KeyHint {
	if m.set.ed.on {
		return []theme.KeyHint{{Key: "←→", Do: "field"}, {Key: "↑↓", Do: "value"}, {Key: "0-9", Do: "type"},
			{Key: "enter", Do: "save"}, {Key: "esc", Do: "cancel"}}
	}
	h := []theme.KeyHint{{Key: "↑↓", Do: "select"}}
	switch m.set.sel {
	case setWake, setBed:
		h = append(h, theme.KeyHint{Key: "enter", Do: "edit"})
	case setSleep, setDaylight, setCompact:
		h = append(h, theme.KeyHint{Key: "enter", Do: "on/off"})
	case setVolume:
		h = append(h, theme.KeyHint{Key: "←→", Do: "volume"}, theme.KeyHint{Key: "enter", Do: "listen"})
	}
	return append(h, theme.KeyHint{Key: "f", Do: "done"}, theme.KeyHint{Key: "esc", Do: "cancel"})
}

// hhmm — минуты от полуночи как «07:30».
func hhmm(min int32) string { return fmt.Sprintf("%02d:%02d", min/60, min%60) }

// settingsView — окно настроек: заголовок и пункты, у выбранного — курсор.
// id картинки шкалы громкости — 0.
func (m model) settingsView(st theme.Styles, w, h int) (string, []bigText) {
	const labelW = 16
	val := lipgloss.NewStyle().Foreground(st.Gray[3])
	var big []bigText
	rows := []string{"  " + st.Header.Render("settings"), ""}
	for i := range nSettings {
		cursor, label := "  ", st.Header
		if i == m.set.sel {
			cursor, label = st.Cursor.Render(theme.GlyphCursor)+" ", st.Selected
		}
		var v string
		switch i {
		case setWake, setBed:
			at := m.sleep.Wake
			if i == setBed {
				at = m.sleep.Bed
			}
			v = val.Render(hhmm(at))
			if m.set.ed.on && i == m.set.sel {
				v = m.sleepEditView(st)
			}
		case setSleep, setDaylight, setCompact:
			on := m.sleep.On
			switch i {
			case setDaylight:
				on = m.daylight
			case setCompact:
				on = m.compactDef
			}
			v = st.Button(theme.Inactive, "off", !on) + " " + st.Button(theme.Active, "on", on)
		case setVolume:
			lit := min(max(m.set.vol/VolumeStep, 0), VolumeSteps)
			if m.gfx && m.cellW > 0 && m.cellH > 0 {
				var b []bigText
				v, b = m.meterStrip(st, lit, 1, len(big))
				big = append(big, b...)
			} else {
				v = st.Selected.Render(strings.Repeat("▮", lit)) + st.Dim.Render(strings.Repeat("▮", VolumeSteps-lit))
			}
			v += val.Render(" " + strconv.Itoa(m.set.vol) + "%")
		}
		rows = append(rows, cursor+label.Width(labelW).Render(settingNames[i])+v)
	}
	if m.actErr != "" {
		rows = append(rows, "", st.Error.Render(m.actErr))
	}
	return lipgloss.JoinVertical(lipgloss.Left, rows...), big
}

// sleepEditView — правится время: выбранный блок мигает, как на табло.
func (m model) sleepEditView(st theme.Styles) string {
	e := m.set.ed
	part := func(i int) string {
		c := st.Gray[3]
		if i == e.block {
			c = st.Blink(m.now, e.picked)
		}
		return lipgloss.NewStyle().Foreground(c).Render(fmt.Sprintf("%02d", e.v[i]))
	}
	return part(0) + st.Selected.Render(":") + part(1)
}

// sleepCells — где на шкале суток время сна: знаки от indent при k знаках
// на час (n = 24·k — конец шкалы). Сон через полночь — два куска.
func sleepCells(x clock.Sleep, k, indent int) map[int]bool {
	cells := map[int]bool{}
	if !x.On {
		return cells
	}
	pos := func(m int32) int { return int(m) * k / 60 }
	from, to := pos(x.Bed), pos(x.Wake)
	n := 24 * k
	mark := func(a, b int) {
		for i := a; i < b; i++ {
			cells[indent+i] = true
		}
	}
	if from < to {
		mark(from, to)
	} else {
		mark(from, n+2) // до конца шкалы, вместе с засечкой и подписью «24»
		mark(0, to)
	}
	return cells
}

// sleepLine — время сна для клетки сведений: «23:00 – 07:00».
func sleepLine(x clock.Sleep) string { return hhmm(x.Bed) + " – " + hhmm(x.Wake) }
