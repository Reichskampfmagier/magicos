package main

import (
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"magicos/internal/clock"
	"magicos/internal/theme"
)

// Экран секундомеров: табло ЧЧ:ММ:СС.д выбранного секундомера, под ним
// список. Пока какой-нибудь идёт, окно перерисовывается каждый кадр
// (theme.PulseFrame) — чтобы десятые доли шли ровно.

// selectedWatch — индекс выбранного секундомера; -1, если их нет.
func (m model) selectedWatch() int {
	for i, w := range m.watches {
		if w.ID == m.watchSel {
			return i
		}
	}
	return -1
}

func watchIDs(l []clock.Stopwatch) []uint32 {
	ids := make([]uint32, len(l))
	for i, w := range l {
		ids[i] = w.ID
	}
	return ids
}

// addWatch — новый запущенный секундомер; он же становится выбранным.
func (m model) addWatch() tea.Cmd {
	return m.act(func(c *clock.Client) (uint32, error) { return c.AddStopwatch() })
}

// watchKey — клавиши экрана секундомеров.
func (m model) watchKey(k string) (tea.Model, tea.Cmd) {
	switch k {
	case "up", "down":
		m.watchSel = moveSel(watchIDs(m.watches), m.watchSel, k)
		return m.repaint()
	case "a":
		if !m.canAdd() {
			return m, nil
		}
		return m, m.addWatch()
	}
	i := m.selectedWatch()
	if i < 0 {
		if k == "enter" && m.canAdd() {
			return m, m.addWatch() // секундомеров нет — Enter создаёт и запускает
		}
		return m, nil
	}
	w := m.watches[i]
	switch k {
	case "enter":
		// run → пауза, pause → продолжить.
		return m, m.act(func(c *clock.Client) (uint32, error) {
			if w.Status == clock.Run {
				return 0, c.StopwatchPause(w.ID)
			}
			return 0, c.StopwatchStart(w.ID)
		})
	case "n":
		m.name = naming{on: true, id: w.ID, text: []rune(w.Name), picked: time.Now()}
		return m.repaint()
	case "x":
		return m.askDelete(w.ID, func(c *clock.Client) error { return c.RemoveStopwatch(w.ID) })
	case "r":
		if state, _ := watchStatus(w, m.now); state == theme.Inactive {
			return m, nil // и так в нуле
		}
		return m.ask(w.ID, "reset?", func(c *clock.Client) error { return c.StopwatchReset(w.ID) })
	case "f":
		if w.Status != clock.Run {
			return m, nil // круг — только у идущего
		}
		return m, m.act(func(c *clock.Client) (uint32, error) { return 0, c.StopwatchLap(w.ID) })
	}
	return m, nil
}

// hmsd — время в виде часов, минут, секунд и десятых долей. Доли
// отбрасываются вниз: секундомер не показывает того, что ещё не прошло.
func hmsd(d time.Duration) ([3]int, int) {
	t := int(d / (100 * time.Millisecond))
	s := t / 10
	return [3]int{s / 3600, s / 60 % 60, s % 60}, t % 10
}

func hmsdString(d time.Duration) string {
	v, tenth := hmsd(d)
	return two(v[0]) + ":" + two(v[1]) + ":" + two(v[2]) + "." + strconv.Itoa(tenth)
}

// watchState — состояние для цвета: run — зелёный, pause — оранжевый ровно.
func watchState(status string) theme.State {
	if status == clock.Run {
		return theme.Active
	}
	return theme.Paused
}

// watchView — экран секундомеров: сверху табло, снизу список.
func (m model) watchView(st theme.Styles, w, h int) (string, []bigText) {
	var d time.Duration
	col := st.Gray[1] // нет секундомеров — тусклые нули
	i := m.selectedWatch()
	if i >= 0 {
		x := m.watches[i]
		d, col = x.Elapsed(m.now), st.Color(watchState(x.Status))
	}
	v, tenth := hmsd(d)
	board := m.board(st, v[:], col)
	board.parts = append(board.parts, bigPart{"." + strconv.Itoa(tenth), col})

	items := make([]item, len(m.watches))
	for j, x := range m.watches {
		state := watchState(x.Status)
		items[j] = item{
			id: x.ID, name: x.Name, state: state, color: st.Color(state),
			info: hmsdString(x.Elapsed(m.now)) + "  " + x.Status,
		}
	}
	return m.listScreen(st, w, h, panel{board: board, label: m.watchLabel(st, i)}, items, i, "no stopwatches")
}

// LabelScale — размер крупной подписи под табло.
const LabelScale = 3

// watchLabel — крупная подпись состояния выбранного секундомера (i):
// Running мигает зелёным, Pause — оранжевый ровно, Inactive —
// серый, пока секундомеров нет. Подписи одной ширины — чтобы подпись не
// сдвигалась и окно не перерисовывалось целиком при смене состояния.
func (m model) watchLabel(st theme.Styles, i int) bigText {
	text, c := "Inactive", st.Color(theme.Inactive)
	if i >= 0 {
		if m.watches[i].Status == clock.Run {
			text, c = "Running", st.SlowBlink(m.now, st.Color(theme.Active))
		} else {
			text, c = "Pause", st.Color(theme.Paused)
		}
	}
	const width = len("Inactive")
	pad := width - len(text)
	text = strings.Repeat(" ", pad/2) + text + strings.Repeat(" ", pad-pad/2)
	return bigText{scale: LabelScale, bold: true, parts: []bigPart{{text, c}}}
}

// watchHints — подсказки экрана секундомеров (вне ввода имени).
func (m model) watchHints() []theme.KeyHint {
	var h []theme.KeyHint
	i := m.selectedWatch()
	switch {
	case i >= 0:
		enter := "start"
		if m.watches[i].Status == clock.Run {
			enter = "pause"
		}
		h = append(h, theme.KeyHint{Key: "enter", Do: enter})
		if m.watches[i].Status == clock.Run {
			h = append(h, theme.KeyHint{Key: "f", Do: "lap"})
		}
		h = append(h, theme.KeyHint{Key: "↑↓", Do: "select"})
	case m.canAdd():
		h = append(h, theme.KeyHint{Key: "enter", Do: "start"})
	}
	if m.canAdd() {
		h = append(h, theme.KeyHint{Key: "a", Do: "new"})
	}
	if i >= 0 {
		h = append(h,
			theme.KeyHint{Key: "n", Do: "name"},
			theme.KeyHint{Key: "r", Do: "reset"},
			theme.KeyHint{Key: "x", Do: "delete"},
		)
	}
	return h
}

// watchesRunning — идёт ли какой-нибудь секундомер (тогда нужны частые кадры).
func (m model) watchesRunning() bool {
	for _, w := range m.watches {
		if w.Status == clock.Run {
			return true
		}
	}
	return false
}
