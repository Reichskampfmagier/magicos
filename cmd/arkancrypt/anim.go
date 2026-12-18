package main

import (
	"image/color"
	"time"

	"magicos/internal/theme"
)

// Анимация значка при открытии и закрытии. Открытие — с поля пароля до
// открытия, закрытие — с вопроса «close?» («kill?» тревожной кнопки) до
// закрытия; закрывает таймер или другой экземпляр — с начала закрытия.
// Штыри — ровно оранжевые, без мигания, по кругу в трёх положениях, шаг
// AnimStep. Корпус при открытии ещё зелёный (как запечатанный), при
// закрытии ещё оранжевый (как открытый). Ядро поворачивается вместе с
// прорезями внутри бороздки: три положения по AnimStep.
//
// Открытие: штыри — запечатан, посередине, открыт, снова запечатан… —
// пока архив не откроется; открылось — штыри встают на место, корпус —
// цвета нового состояния, ядро поворачивается. Закрытие — наоборот:
// сначала поворачивается ядро (прорези встают напротив штырей), потом
// штыри по кругу — открыт, посередине, запечатан… — пока не закроется.
// Закрытие доигрывается до конца, даже если архив закрылся сразу:
// поворот ядра и штыри до «запечатан», тогда корпус — зелёный.
// Отменили (Esc, неверный пароль и выход) — значок сразу как был.
//
// Тревожная кнопка при занятом архиве ("alarm") — с самого нажатия весь
// замок фиолетовый (занято), анимация как у закрытия: сначала поворот
// ядра, потом штыри, но только между «открыт» и «посередине» — пока архив
// занят. Убили держателей — обычное закрытие с того места, где ядро.
// Остальные процессы (создание, бэкап, восстановление, смена пароля) —
// мигание, как раньше.

// AnimStep — шаг анимации штырей и поворота ядра.
const AnimStep = 500 * time.Millisecond

// AnimSettle — сколько после конца анимации ждать нового состояния
// архива (оно приходит отдельным снимком): открылось — повернуть ядро,
// закрылось — доиграть закрытие.
const AnimSettle = 3 * time.Second

// iconAnim — идущая анимация штырей: "opening", "closing" или "alarm", с
// какого момента и где ядро; run — процесс уже идёт (не только вопрос).
type iconAnim struct {
	dir  string
	at   time.Time
	mark int
	run  bool
}

// iconTurn — поворот ядра после открытия: с какого момента, откуда и куда.
type iconTurn struct {
	at       time.Time
	from, to int
}

// animDir — какая анимация штырей нужна сейчас ("" — никакой).
func (m model) animDir() string {
	switch {
	case !m.panicAt.IsZero() || (m.alarm && len(m.snap.holders) > 0):
		return "alarm" // «kill?» или тревожная кнопка проверяет занятый архив
	case m.asking || m.working == "opening" || m.snap.doing == "opening":
		return "opening"
	case m.confirm == "close" || m.working == "closing" || m.snap.doing == "closing":
		return "closing"
	}
	return ""
}

// restMark — где ядро у архива как он есть: открыт хоть наполовину — 2.
func (m model) restMark() int {
	if m.iconOpen() {
		return 2
	}
	return 0
}

// trackAnim — после каждого сообщения: началась или кончилась анимация,
// пора ли поворачивать ядро после открытия.
func (m *model) trackAnim() {
	now := time.Now()
	if m.anim.dir != "" && (m.working == m.anim.dir || m.snap.doing == m.anim.dir) {
		m.anim.run = true
	}
	if dir := m.animDir(); dir != m.anim.dir {
		m.ending, m.finish, m.turn = iconAnim{}, iconAnim{}, iconTurn{}
		switch {
		case dir == "" && m.anim.dir == "opening": // ждём открытого — повернуть ядро
			m.ending, m.endAt = m.anim, now
		case dir == "" && m.anim.dir == "closing" && m.anim.run: // доиграть
			m.finish, m.endAt = m.anim, now
		}
		mark := m.restMark()
		if closingLike(dir) && closingLike(m.anim.dir) {
			mark = animMark(m.anim, now) // тревога → закрытие: ядро не поворачивается назад
		}
		m.anim = iconAnim{dir: dir, at: now, mark: mark}
		m.now = now
	}
	if m.finish.dir != "" {
		closed := m.loaded && m.working == "" && m.snap.doing == "" && m.snap.s.Stage == stClosed
		switch {
		case closed && closingDone(m.finish, m.now):
			m.finish = iconAnim{}
		case !closed && now.Sub(m.endAt) > AnimSettle:
			m.finish = iconAnim{} // не закрылось: значок как есть
		}
	}
	if m.ending.dir == "" {
		return
	}
	switch { // ждём открытого архива: тогда ядро поворачивается
	case m.loaded && m.working == "" && m.snap.doing == "" && m.snap.s.Stage == stMounted:
		if m.ending.mark != 2 {
			m.turn = iconTurn{at: now, from: m.ending.mark, to: 2}
			m.now = now
		}
		m.ending = iconAnim{}
	case now.Sub(m.endAt) > AnimSettle:
		m.ending = iconAnim{} // отменили: архив как был
	}
}

// turning — ядро ещё поворачивается.
func (m model) turning() bool {
	return !m.turn.at.IsZero() && m.now.Sub(m.turn.at) < 2*AnimStep
}

// steps — сколько шагов AnimStep прошло за d.
func steps(d time.Duration) int { return int(max(d, 0) / AnimStep) }

// closingLike — анимация, которая начинается с поворота ядра к «запечатан».
func closingLike(dir string) bool { return dir == "closing" || dir == "alarm" }

// animMark — где ядро у анимации a в момент now.
func animMark(a iconAnim, now time.Time) int {
	if !closingLike(a.dir) {
		return a.mark
	}
	return max(a.mark-steps(now.Sub(a.at)), 0)
}

// closingDone — закрытие a в момент now дошло до кадра «запечатан»:
// ядро повернулось (a.mark шагов), штыри задвинуты.
func closingDone(a iconAnim, now time.Time) bool {
	k := steps(now.Sub(a.at)) - a.mark
	return k >= 2 && k%3 == 2
}

// iconFrames — кадры значка, которые сейчас идут по кругу, и текущий.
func (m model) iconFrames() ([]iconLook, int) {
	pinsOn := m.st.Color(theme.Progress)
	a := m.anim
	if a.dir == "" {
		a = m.finish // закрылось — доигрываем
	}
	if d := a.dir; d != "" {
		body := m.st.Color(theme.Active) // ещё запечатан
		if d == "closing" {
			body = m.st.Color(theme.Paused) // ещё открыт
		}
		k := steps(m.now.Sub(a.at))
		if d == "alarm" {
			return alarmFrames(a, m.st.Color(theme.Busy), k)
		}
		if d == "opening" {
			frames := make([]iconLook, 3)
			for p := range frames {
				frames[p] = iconLook{body: body, pins: pinsOn, pin: p, mark: a.mark}
			}
			return frames, k % 3
		}
		// Закрытие: ядро от anim.mark до 0 (штыри выдвинуты), потом штыри
		// 2, 1, 0, 2…
		var frames []iconLook
		for mark := a.mark; mark > 0; mark-- {
			frames = append(frames, iconLook{body: body, pins: pinsOn, pin: 2, mark: mark})
		}
		turn := len(frames)
		for p := 2; p >= 0; p-- {
			frames = append(frames, iconLook{body: body, pins: pinsOn, pin: p, mark: 0})
		}
		if k < turn {
			return frames, k
		}
		return frames, turn + (k-turn)%3
	}

	pin := m.restMark()
	state, _ := m.view()
	c := m.stateColor(m.st, state)
	if m.turning() {
		t := m.turn
		frames := make([]iconLook, 3)
		for k := range frames {
			mark := t.from + k
			if t.to < t.from {
				mark = t.from - k
			}
			frames[k] = iconLook{body: c, pins: c, pin: pin, mark: mark}
		}
		return frames, min(steps(m.now.Sub(t.at)), 2)
	}
	look := iconLook{body: c, pins: c, pin: pin, mark: pin}
	if state == theme.Progress { // мигание: горит или погас до gray0
		off := iconLook{body: m.st.Gray[0], pins: m.st.Gray[0], pin: pin, mark: pin}
		if theme.ProgressOn(m.now) {
			return []iconLook{look, off}, 0
		}
		return []iconLook{look, off}, 1
	}
	return []iconLook{look}, 0
}

// alarmFrames — кадры тревоги a (цвет c) и текущий на шаге k: ядро от
// a.mark до 0 (штыри выдвинуты), потом штыри 2, 1, 2, 1… — архив занят,
// до конца не задвинуть.
func alarmFrames(a iconAnim, c color.Color, k int) ([]iconLook, int) {
	var frames []iconLook
	for mark := a.mark; mark > 0; mark-- {
		frames = append(frames, iconLook{body: c, pins: c, pin: 2, mark: mark})
	}
	turn := len(frames)
	frames = append(frames, iconLook{body: c, pins: c, pin: 2}, iconLook{body: c, pins: c, pin: 1})
	if k < turn {
		return frames, k
	}
	return frames, turn + (k-turn)%2
}
