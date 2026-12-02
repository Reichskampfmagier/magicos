package main

import "time"

// editor — редактирование на табло (A — новое, F — изменить). Поля идут
// цепочкой, ←/→ — соседнее поле. Первые switches полей — переключатели
// (дни недели будильника): ↑ включает, ↓ выключает. Дальше — блоки табло
// по две цифры, у каждого свой предел: у таймера часы, минуты, секунды
// (99:59:59), у будильника часы и минуты (23:59). Правила ввода одни на всех.
type editor struct {
	on       bool
	id       uint32 // что меняем; 0 — новое
	v        []int  // значения полей слева направо (у переключателя 0 или 1)
	max      []int  // самое большое значение каждого поля
	switches int    // сколько первых полей — переключатели
	block    int    // выбранное поле
	typed    bool   // в выбранный блок уже вводили цифры

	picked time.Time // когда выбрали поле: оно коротко гаснет (theme.Blink)
}

// newEditor открывает редактор: значения v, пределы max, мигает поле block.
func newEditor(id uint32, v, max []int, block int) editor {
	return editor{on: true, id: id, v: v, max: max, block: block, picked: time.Now()}
}

// timerEditor — табло таймера со временем total; мигает блок секунд.
func timerEditor(id uint32, total time.Duration) editor {
	s := int(total / time.Second)
	return newEditor(id, []int{s / 3600, s / 60 % 60, s % 60}, []int{99, 59, 59}, 2)
}

// onSwitch — выбран переключатель, а не блок цифр.
func (e editor) onSwitch() bool { return e.block < e.switches }

// digits — значения блоков табло (без переключателей) и номер выбранного
// среди них (-1, если выбран переключатель).
func (e editor) digits() ([]int, int) {
	if e.onSwitch() {
		return e.v[e.switches:], -1
	}
	return e.v[e.switches:], e.block - e.switches
}

// move — соседнее поле (←/→), без перехода по кругу.
func (e *editor) move(d int) {
	b := min(max(e.block+d, 0), len(e.v)-1)
	if b != e.block {
		e.picked = time.Now()
	}
	e.block = b
	e.typed = false
}

// step — значение блока на d больше (↑/↓), по кругу. Переключатель ↑
// включает, ↓ выключает.
func (e *editor) step(d int) {
	e.typed = false
	if e.onSwitch() {
		e.v[e.block] = 0
		if d > 0 {
			e.v[e.block] = 1
		}
		return
	}
	n := e.max[e.block] + 1
	e.v[e.block] = ((e.v[e.block]+d)%n + n) % n
}

// digit — цифра с клавиатуры: первая встаёт в правый разряд блока,
// следующая сдвигает её влево, старшая выпадает. Больше предела — значит
// предел: минуты 78 становятся 59, часы будильника 31 — 23. У
// переключателя цифр нет.
func (e *editor) digit(d int) {
	if e.onSwitch() {
		return
	}
	v := d
	if e.typed {
		v = e.v[e.block]%10*10 + d
	}
	e.v[e.block] = min(v, e.max[e.block])
	e.typed = true
}

// total — время на табло таймера (часы, минуты, секунды).
func (e editor) total() time.Duration {
	return time.Duration(e.v[0])*time.Hour + time.Duration(e.v[1])*time.Minute + time.Duration(e.v[2])*time.Second
}
