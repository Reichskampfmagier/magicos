package main

import (
	"image/color"
	"slices"
	"time"

	tea "charm.land/bubbletea/v2"

	"magicos/internal/clock"
	"magicos/internal/theme"
)

// Экран таймеров: табло с остатком выбранного таймера, под ним список.

// selected — индекс выбранного таймера; -1, если таймеров нет.
func (m model) selected() int {
	for i, t := range m.timers {
		if t.ID == m.sel {
			return i
		}
	}
	return -1
}

func timerIDs(l []clock.Timer) []uint32 {
	ids := make([]uint32, len(l))
	for i, t := range l {
		ids[i] = t.ID
	}
	return ids
}

// timerKey — клавиши экрана таймеров (не в редакторе).
func (m model) timerKey(k string) (tea.Model, tea.Cmd) {
	switch k {
	case "up", "down":
		m.sel = moveSel(timerIDs(m.timers), m.sel, k)
		return m.repaint()
	case "a":
		if !m.canAdd() {
			return m, nil
		}
		m.ed = timerEditor(0, 0)
		return m.repaint()
	}
	i := m.selected()
	if i < 0 {
		return m, nil
	}
	t := m.timers[i]
	switch k {
	case "enter":
		// wait/pause → старт, run → пауза, alert → сброс в wait.
		return m, m.act(func(c *clock.Client) (uint32, error) {
			switch t.Status {
			case clock.Run:
				return 0, c.Pause(t.ID)
			case clock.Alert:
				return 0, c.Reset(t.ID)
			default:
				return 0, c.Start(t.ID)
			}
		})
	case "f":
		m.ed = timerEditor(t.ID, t.TotalDuration())
		return m.repaint()
	case "n":
		m.name = naming{on: true, id: t.ID, text: []rune(t.Name), picked: time.Now()}
		return m.repaint()
	case "x":
		return m.askDelete(t.ID, func(c *clock.Client) error { return c.Remove(t.ID) })
	case "r":
		if t.Status == clock.Wait {
			return m, nil // и так сброшен
		}
		return m.ask(t.ID, "reset?", func(c *clock.Client) error { return c.Reset(t.ID) })
	}
	return m, nil
}

// saveTimer — что сделать по Enter в редакторе: создать или изменить
// таймер. nil — нечего: нулевой таймер не создаём.
func (m model) saveTimer(e editor) func(*clock.Client) (uint32, error) {
	total, id := e.total(), e.id
	if total <= 0 {
		return nil
	}
	return func(c *clock.Client) (uint32, error) {
		if id == 0 {
			return c.Add(total)
		}
		return id, c.Set(id, total)
	}
}

// hms — время в виде ЧЧ:ММ:СС, секунды округляются вверх: пока таймер
// не сработал, на нём хотя бы 00:00:01.
func hms(d time.Duration) [3]int {
	s := int((d + time.Second - 1) / time.Second)
	return [3]int{s / 3600, s / 60 % 60, s % 60}
}

func hmsString(d time.Duration) string {
	v := hms(d)
	return two(v[0]) + ":" + two(v[1]) + ":" + two(v[2])
}

// timerState — состояние для цвета: run — зелёный, pause — оранжевый,
// alert — красный мигающий, wait — белый.
func timerState(status string) theme.State {
	switch status {
	case clock.Run:
		return theme.Active
	case clock.Pause:
		return theme.Paused
	case clock.Alert:
		return theme.Alert
	default:
		return theme.Inactive
	}
}

func timerColor(st theme.Styles, status string) color.Color {
	if status == clock.Wait {
		return st.Gray[3] // wait — белый
	}
	return st.Color(timerState(status))
}

// timerView — экран таймеров: сверху табло, снизу список.
func (m model) timerView(st theme.Styles, w, h int) (string, []bigText) {
	v, col := [3]int{}, st.Gray[1] // нет таймеров — тусклые нули
	i := m.selected()
	if i >= 0 {
		t := m.timers[i]
		v, col = hms(t.Remaining(m.now)), timerColor(st, t.Status)
	}
	items := make([]item, len(m.timers))
	for j, t := range m.timers {
		items[j] = item{
			id: t.ID, name: t.Name, state: timerState(t.Status), color: timerColor(st, t.Status),
			info: hmsString(t.Remaining(m.now)) + "  " + hmsString(t.TotalDuration()) + "  " + t.Status,
		}
	}
	cur := -1
	if i >= 0 {
		cur = slices.Index(timerStatuses, m.timers[i].Status)
	}
	p := panel{board: m.board(st, v[:], col), below: buttons(st, timerButtons, timerStatuses, cur)}
	return m.listScreen(st, w, h, p, items, i, "no timers")
}

// Кнопки состояний таймера под табло.
var (
	timerStatuses = []string{clock.Wait, clock.Run, clock.Pause, clock.Alert}
	timerButtons  = []theme.State{theme.Inactive, theme.Active, theme.Paused, theme.Alert}
)

// timerHints — подсказки экрана таймеров (вне редактора и ввода имени).
func (m model) timerHints() []theme.KeyHint {
	var h []theme.KeyHint
	i := m.selected()
	if i >= 0 {
		enter := "start"
		switch m.timers[i].Status {
		case clock.Run:
			enter = "pause"
		case clock.Alert:
			enter = "reset"
		}
		h = append(h, theme.KeyHint{Key: "enter", Do: enter}, theme.KeyHint{Key: "↑↓", Do: "select"})
	}
	if m.canAdd() {
		h = append(h, theme.KeyHint{Key: "a", Do: "new"})
	}
	if i >= 0 {
		h = append(h,
			theme.KeyHint{Key: "f", Do: "edit time"},
			theme.KeyHint{Key: "n", Do: "name"},
			theme.KeyHint{Key: "r", Do: "reset"},
			theme.KeyHint{Key: "x", Do: "delete"},
		)
	}
	return h
}

// timersPulsing — есть ли на экране таймеров что-то мигающее.
func (m model) timersPulsing() bool {
	for _, t := range m.timers {
		if t.Status == clock.Alert {
			return true
		}
	}
	return false
}
