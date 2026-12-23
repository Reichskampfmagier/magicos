package main

import (
	"image/color"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"magicos/internal/theme"
)

// frameAt — кадр значка через d после начала анимации.
func frameAt(m model, from time.Time, d time.Duration) iconLook {
	m.now = from.Add(d)
	frames, cur := m.iconFrames()
	return frames[cur]
}

func same(a, b color.Color) bool { return hex(a) == hex(b) }

// Открытие: с поля пароля штыри оранжевые по кругу 0, 1, 2, 0…, корпус
// зелёный, ядро стоит; открылось — ядро поворачивается 0, 1, 2 по шагу.
// Отмена — без поворота.
func TestAnimOpening(t *testing.T) {
	m := newModel(testPaths(t), udisks{}, nil)
	m.loaded = true
	m.snap = snapshot{exists: true, free: MinFree, s: archState{Stage: stClosed}}
	m = key(m, tea.KeyEnter, "")
	if !m.asking || m.anim.dir != "opening" {
		t.Fatalf("password field must start the opening animation, got %q", m.anim.dir)
	}
	for i, want := range []int{0, 1, 2, 0, 1} {
		l := frameAt(m, m.anim.at, time.Duration(i)*AnimStep+AnimStep/10)
		if l.pin != want || l.mark != 0 {
			t.Errorf("step %d: pin %d mark %d, want pin %d mark 0", i, l.pin, l.mark, want)
		}
		if !same(l.body, m.st.Color(theme.Active)) || !same(l.pins, m.st.Color(theme.Progress)) {
			t.Errorf("step %d: body must stay green, pins orange", i)
		}
	}

	// Открылось: пароль ушёл, пришёл снимок с открытым архивом.
	m.asking = false
	next, _ := m.Update(snapMsg(snapshot{exists: true, s: archState{Stage: stMounted, Mount: "/m"}}))
	m = next.(model)
	if m.anim.dir != "" || m.turn.at.IsZero() || m.turn.from != 0 || m.turn.to != 2 {
		t.Fatalf("opened: want core turn 0→2, got anim %q turn %+v", m.anim.dir, m.turn)
	}
	for i, want := range []int{0, 1, 2} {
		l := frameAt(m, m.turn.at, time.Duration(i)*AnimStep+AnimStep/10)
		if l.mark != want || l.pin != 2 || !same(l.body, m.st.Color(theme.Paused)) {
			t.Errorf("turn step %d: mark %d pin %d, want mark %d pin 2, body orange", i, l.mark, l.pin, want)
		}
	}
	m.now = m.turn.at.Add(3 * AnimStep)
	if m.turning() {
		t.Error("turn must end after three positions")
	}

	// Отмена: Esc в поле пароля — архив как был, ядро не поворачивается.
	m = newModel(testPaths(t), udisks{}, nil)
	m.loaded = true
	m.snap = snapshot{exists: true, free: MinFree, s: archState{Stage: stClosed}}
	m = key(key(m, tea.KeyEnter, ""), tea.KeyEscape, "")
	if m.anim.dir != "" || m.ending.dir != "opening" {
		t.Fatal("esc must stop the animation and wait for the result")
	}
	next, _ = m.Update(snapMsg(m.snap))
	if m = next.(model); !m.turn.at.IsZero() {
		t.Error("cancelled opening must not turn the core")
	}
	m.endAt = time.Now().Add(-AnimSettle - time.Second)
	m.trackAnim()
	if m.ending.dir != "" {
		t.Error("waiting must end after AnimSettle")
	}
}

// Закрытие: с вопроса «close?» сначала ядро 2, 1, 0 (штыри выдвинуты),
// потом штыри по кругу 2, 1, 0, 2…, корпус оранжевый; закрылось — без
// поворота (ядро уже на месте).
func TestAnimClosing(t *testing.T) {
	m := newModel(testPaths(t), udisks{}, nil)
	m.loaded = true
	m.snap = snapshot{exists: true, s: archState{Stage: stMounted, Mount: "/m"}}
	m = key(m, 'f', "f")
	if m.confirm != "close" || m.anim.dir != "closing" {
		t.Fatalf("close? must start the closing animation, got %q", m.anim.dir)
	}
	for i, want := range [][2]int{{2, 2}, {1, 2}, {0, 2}, {0, 1}, {0, 0}, {0, 2}, {0, 1}} {
		l := frameAt(m, m.anim.at, time.Duration(i)*AnimStep+AnimStep/10)
		if l.mark != want[0] || l.pin != want[1] || !same(l.body, m.st.Color(theme.Paused)) || !same(l.pins, m.st.Color(theme.Progress)) {
			t.Errorf("step %d: mark %d pin %d, want mark %d pin %d, body and pins orange", i, l.mark, l.pin, want[0], want[1])
		}
	}
	m.confirm = ""
	next, _ := m.Update(snapMsg(snapshot{exists: true, s: archState{Stage: stClosed}}))
	m = next.(model)
	if !m.turn.at.IsZero() || m.ending.dir != "" {
		t.Fatalf("closed: no turn at the end, got %+v", m.turn)
	}
	frames, cur := m.iconFrames()
	if l := frames[cur]; l.mark != 0 || l.pin != 0 || !same(l.body, m.st.Color(theme.Active)) {
		t.Errorf("closed: mark %d pin %d, want sealed and green", l.mark, l.pin)
	}
}

// Закрытие доигрывается до конца, даже если архив закрылся сразу после
// Enter: ядро поворачивается, штыри доходят до «запечатан», тогда значок —
// как у запечатанного. Отмена вопроса — сразу как был.
func TestAnimClosingFinishes(t *testing.T) {
	m := newModel(testPaths(t), udisks{}, nil)
	m.loaded = true
	m.snap = snapshot{exists: true, s: archState{Stage: stMounted, Mount: "/m"}}
	m = key(key(m, 'f', "f"), tea.KeyEnter, "")
	if m.working != "closing" || !m.anim.run {
		t.Fatal("enter must start closing")
	}
	at := m.anim.at
	m.working = "" // закрылось сразу
	next, _ := m.Update(snapMsg(snapshot{exists: true, s: archState{Stage: stClosed}}))
	m = next.(model)
	if m.finish.dir != "closing" || !m.animate() {
		t.Fatal("closing animation must keep playing after a quick close")
	}
	for i, want := range [][2]int{{2, 2}, {1, 2}, {0, 2}, {0, 1}} {
		m.now = at.Add(time.Duration(i)*AnimStep + AnimStep/10)
		m.trackAnim()
		frames, cur := m.iconFrames()
		if l := frames[cur]; m.finish.dir == "" || l.mark != want[0] || l.pin != want[1] || !same(l.body, m.st.Color(theme.Paused)) {
			t.Errorf("step %d: finish %q mark %d pin %d, want mark %d pin %d, orange", i, m.finish.dir, l.mark, l.pin, want[0], want[1])
		}
	}
	m.now = at.Add(4*AnimStep + AnimStep/10)
	m.trackAnim()
	frames, cur := m.iconFrames()
	if l := frames[cur]; m.finish.dir != "" || l.mark != 0 || l.pin != 0 || !same(l.body, m.st.Color(theme.Active)) {
		t.Errorf("end: finish %q mark %d pin %d, want sealed and green", m.finish.dir, l.mark, l.pin)
	}

	// Вопрос «close?» отменили — доигрывать нечего.
	m = newModel(testPaths(t), udisks{}, nil)
	m.loaded = true
	m.snap = snapshot{exists: true, s: archState{Stage: stMounted, Mount: "/m"}}
	m = key(key(m, 'f', "f"), tea.KeyEscape, "")
	if m.anim.dir != "" || m.finish.dir != "" {
		t.Error("cancelled close? must stop at once")
	}
}

// Тревожная кнопка при занятом архиве: с самого нажатия замок фиолетовый,
// анимация как у закрытия — ядро 2, 1, 0, потом штыри только 2, 1, 2, 1…
// «kill?» её не перезапускает. Убили — закрытие с того места, где ядро.
func TestAnimAlarm(t *testing.T) {
	m := newModel(testPaths(t), udisks{}, nil)
	m.loaded = true
	busy := snapshot{exists: true, s: archState{Stage: stMounted, Mount: "/m"}, holders: []holder{{PID: 7, Name: "vim"}}}
	m.snap = busy
	next, _ := m.Update(panicMsg{})
	if m = next.(model); m.working != "closing" || m.anim.dir != "alarm" {
		t.Fatalf("alarm on a busy archive must be purple at once, got %q", m.anim.dir)
	}
	at := m.anim.at
	next, _ = m.Update(panicAskMsg{s: busy})
	if m = next.(model); m.anim.dir != "alarm" || !m.anim.at.Equal(at) {
		t.Fatal("kill? must keep the same alarm animation")
	}
	for i, want := range [][2]int{{2, 2}, {1, 2}, {0, 2}, {0, 1}, {0, 2}, {0, 1}} {
		l := frameAt(m, at, time.Duration(i)*AnimStep+AnimStep/10)
		purple := m.st.Color(theme.Busy)
		if l.mark != want[0] || l.pin != want[1] || !same(l.body, purple) || !same(l.pins, purple) {
			t.Errorf("step %d: mark %d pin %d, want mark %d pin %d, all purple", i, l.mark, l.pin, want[0], want[1])
		}
	}

	m.anim.at = time.Now().Add(-3 * AnimStep) // ядро уже повернулось
	m = key(m, tea.KeyEnter, "")              // убить сейчас
	if m.anim.dir != "closing" || m.anim.mark != 0 {
		t.Fatalf("kill: want closing from core 0, got %q mark %d", m.anim.dir, m.anim.mark)
	}
	for i, want := range []int{2, 1, 0} {
		l := frameAt(m, m.anim.at, time.Duration(i)*AnimStep+AnimStep/10)
		if l.mark != 0 || l.pin != want || !same(l.body, m.st.Color(theme.Paused)) {
			t.Errorf("closing step %d: mark %d pin %d, want mark 0 pin %d, orange", i, l.mark, l.pin, want)
		}
	}
}
