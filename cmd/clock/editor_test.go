package main

import (
	"testing"
	"time"
)

func TestEditorDigits(t *testing.T) {
	e := timerEditor(0, 0)
	e.digit(4) // секунды: 04
	e.digit(5) // 45
	if e.v[2] != 45 {
		t.Fatalf("seconds = %d", e.v[2])
	}
	e.digit(7) // 57: старшая 4 выпала
	if e.v[2] != 57 {
		t.Fatalf("seconds = %d", e.v[2])
	}
	e.digit(8) // 78 → 59
	if e.v[2] != 59 {
		t.Fatalf("seconds = %d, want 59", e.v[2])
	}
	e.move(-1) // минуты: первая цифра снова в правый разряд
	e.digit(3)
	if e.v[1] != 3 {
		t.Fatalf("minutes = %d", e.v[1])
	}
	e.move(-1)
	e.digit(9)
	e.digit(9) // часы: 99 — можно
	if e.v[0] != 99 {
		t.Fatalf("hours = %d", e.v[0])
	}
	if got := e.total(); got != 99*time.Hour+3*time.Minute+59*time.Second {
		t.Fatalf("total = %v", got)
	}
}

func TestEditorStep(t *testing.T) {
	e := timerEditor(0, 90*time.Second) // 00:01:30
	if [3]int(e.v) != [3]int{0, 1, 30} || e.block != 2 {
		t.Fatalf("start: %+v", e)
	}
	e.step(30) // 30+30 = 60 → 0 по кругу
	if e.v[2] != 0 {
		t.Fatalf("seconds = %d", e.v[2])
	}
	e.step(-1)
	if e.v[2] != 59 {
		t.Fatalf("seconds = %d", e.v[2])
	}
	e.move(-5) // дальше часов не уходит
	e.step(-1)
	if e.block != 0 || e.v[0] != 99 {
		t.Fatalf("hours: %+v", e)
	}
	e.move(+5)
	if e.block != 2 {
		t.Fatalf("block = %d", e.block)
	}
}

// Будильник: два блока, часы до 23. Каждый блок помнит свой предел.
func TestEditorAlarmLimits(t *testing.T) {
	e := newEditor(0, []int{7, 30}, []int{23, 59}, 1)
	e.digit(7)
	e.digit(8) // минуты 78 → 59
	if e.v[1] != 59 {
		t.Fatalf("minutes = %d, want 59", e.v[1])
	}
	e.move(+1) // правее минут блоков нет
	if e.block != 1 {
		t.Fatalf("block = %d", e.block)
	}
	e.move(-1)
	e.digit(3)
	e.digit(1) // часы 31 → 23
	if e.v[0] != 23 {
		t.Fatalf("hours = %d, want 23", e.v[0])
	}
	e.step(+1) // 23 + 1 → 0 по кругу
	if e.v[0] != 0 {
		t.Fatalf("hours = %d, want 0", e.v[0])
	}
}

// Дни недели в редакторе будильника: цепочка Mo … Su, часы, минуты.
// На дне ↑ включает, ↓ выключает, цифры не действуют.
func TestEditorDays(t *testing.T) {
	e := alarmEditor(0, 7, 30, 0)
	if e.block != 8 || e.onSwitch() {
		t.Fatalf("start: block %d", e.block)
	}
	e.move(-2) // минуты → часы → воскресенье
	if e.block != 6 || !e.onSwitch() {
		t.Fatalf("block = %d", e.block)
	}
	e.step(+1)
	e.step(+1) // повторное ↑ не выключает
	e.digit(5) // цифры на дне — ничего
	e.move(-6) // понедельник
	e.step(+1)
	e.move(+1) // вторник: ↑ и сразу ↓
	e.step(+1)
	e.step(-1)
	if got := editorDays(e); got != 1|1<<6 {
		t.Fatalf("days = %07b, want Mo+Su", got)
	}
	if v, sel := e.digits(); v[0] != 7 || v[1] != 30 || sel != -1 {
		t.Fatalf("digits = %v, sel %d", v, sel)
	}
	// Дни из будильника попадают в редактор.
	if got := editorDays(alarmEditor(1, 7, 30, 0b0011111)); got != 0b0011111 {
		t.Fatalf("weekdays = %07b", got)
	}
}
