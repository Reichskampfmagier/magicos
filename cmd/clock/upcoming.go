package main

import (
	"image/color"
	"math"
	"strings"
	"time"

	"charm.land/lipgloss/v2"

	"magicos/internal/clock"
	"magicos/internal/theme"
)

// Предстоящее на экране времени: что сработает дальше — идущие таймеры,
// включённые будильники, события календаря. На шкале суток — тонкие
// цветные полоски с буквой над ними, на циферблате — закрашенные клетки
// кольца минут против часа срабатывания.
//
// Цвет — по виду: таймер — оранжевый, будильник — зелёный, событие —
// красный. Несколько разных в одном месте — фиолетовый, буквы через
// запятую: «T,A».

// kind — вид предстоящего; порядок — порядок букв в «T,A,N».
type kind int

const (
	kindTimer kind = iota
	kindAlarm
	kindEvent
)

var kindLetters = [...]string{"T", "A", "N"}

// upcomingItem — что и когда сработает.
type upcomingItem struct {
	at   time.Time
	kind kind
}

// upcoming — всё, что сработает после now: идущие таймеры (их конец),
// включённые будильники (ближайший звонок), ждущие события.
func (m model) upcoming() []upcomingItem {
	var out []upcomingItem
	add := func(ms int64, k kind) {
		if at := time.UnixMilli(ms); ms > 0 && at.After(m.now) {
			out = append(out, upcomingItem{at, k})
		}
	}
	for _, t := range m.timers {
		if t.Status == clock.Run {
			add(t.Deadline, kindTimer)
		}
	}
	for _, a := range m.alarms {
		if a.Status == clock.On {
			add(a.At, kindAlarm)
		}
	}
	for _, e := range m.events {
		if e.Status == clock.On {
			add(e.At, kindEvent)
		}
	}
	return out
}

// kinds — набор видов в одном месте (бит на вид).
type kinds uint8

func (k kinds) with(x kind) kinds { return k | 1<<x }

// letters — буквы видов через запятую, в порядке T, A, N.
func (k kinds) letters() string {
	var l []string
	for x := range kindLetters {
		if k&(1<<x) != 0 {
			l = append(l, kindLetters[x])
		}
	}
	return strings.Join(l, ",")
}

// color — цвет места: один вид — его цвет, несколько — фиолетовый. Цвета
// ровные, не мигают: это ещё не сработавшее.
func (k kinds) color(st theme.Styles) color.Color {
	switch k {
	case 1 << kindTimer:
		return st.Color(theme.Paused) // оранжевый
	case 1 << kindAlarm:
		return st.Color(theme.Active) // зелёный
	case 1 << kindEvent:
		return st.Color(theme.Seen) // красный
	}
	return st.Color(theme.Busy) // фиолетовый
}

// dayMarks — предстоящее сегодня на шкале суток: где (знак строки) и
// какие виды. k — знаков на час, indent — где начинается шкала.
func (m model) dayMarks(k, indent int) map[int]kinds {
	marks := map[int]kinds{}
	y, mo, d := m.now.Date()
	for _, it := range m.upcoming() {
		at := it.at.In(m.now.Location())
		if ay, amo, ad := at.Date(); ay != y || amo != mo || ad != d {
			continue
		}
		h := float64(at.Hour()) + float64(at.Minute())/60 + float64(at.Second())/3600
		p := indent + int(h*float64(k))
		marks[p] = marks[p].with(it.kind)
	}
	return marks
}

// markLetterCells — строка букв над полосками шириной w: буквы — по
// центру над своей полоской, цветом полоски.
func markLetterCells(st theme.Styles, w int, marks map[int]kinds) []cell {
	row := make([]cell, w)
	for i := range row {
		row[i] = cell{' ', nil, nil}
	}
	for p := range w {
		ks, ok := marks[p]
		if !ok {
			continue
		}
		l := []rune(ks.letters())
		start := min(max(p-(len(l)-1)/2, 0), w-len(l))
		for i, r := range l {
			row[start+i] = cell{r, ks.color(st), nil}
		}
	}
	return row
}

// renderCells — строка знаков, каждый своим цветом (nil — цвет подписи)
// и фоном.
func renderCells(st theme.Styles, row []cell) string {
	var b strings.Builder
	for i := 0; i < len(row); {
		j := i
		for j < len(row) && row[j].c == row[i].c && row[j].bg == row[i].bg {
			j++
		}
		var s strings.Builder
		for _, c := range row[i:j] {
			s.WriteRune(c.r)
		}
		c := row[i].c
		if c == nil {
			c = st.Gray[1]
		}
		style := lipgloss.NewStyle().Foreground(c)
		if row[i].bg != nil {
			style = style.Background(row[i].bg)
		}
		b.WriteString(style.Render(s.String()))
		i = j
	}
	return b.String()
}

// dialMark — закрашенная клетка кольца минут на циферблате: номер клетки
// (0–59, по часовой от 12), цвет и яркая ли (сработает в ближайшие
// 12 часов; дальше, до суток, — очень тусклая).
type dialMark struct {
	cell   int
	c      color.Color
	bright bool
}

// dialCell — 12 минут: столько часовая стрелка идёт через клетку кольца.
const dialCell = 12 * time.Minute

// dialMarks — предстоящее на циферблате: клетка — против часа
// срабатывания. Ближнее — то, до чего часовая стрелка дойдёт на этом
// круге (считая от начала клетки, где она сейчас), — яркое; на следующем
// круге — очень тусклое; дальше не показывается. Так в 11:00 событие
// в 23:00 — тусклое. Если в клетке есть и ближнее, и дальнее, горит ближнее.
func (m model) dialMarks(st theme.Styles) []dialMark {
	var near, far [60]kinds
	now := m.now
	y, mo, d := now.Date()
	midnight := time.Date(y, mo, d, 0, 0, 0, 0, now.Location())
	start := midnight.Add(now.Sub(midnight) / dialCell * dialCell) // начало клетки стрелки
	for _, it := range m.upcoming() {
		lap := it.at.Sub(start) / (12 * time.Hour)
		if lap > 1 {
			continue
		}
		at := it.at.In(now.Location())
		h := float64(at.Hour()%12) + float64(at.Minute())/60 + float64(at.Second())/3600
		c := int(math.Floor(h*5)) % 60 // 5 клеток на час
		if lap == 0 {
			near[c] = near[c].with(it.kind)
		} else {
			far[c] = far[c].with(it.kind)
		}
	}
	var out []dialMark
	for c := range 60 {
		switch {
		case near[c] != 0:
			out = append(out, dialMark{c, near[c].color(st), true})
		case far[c] != 0:
			out = append(out, dialMark{c, st.Faint(far[c].color(st)), false})
		}
	}
	return out
}
