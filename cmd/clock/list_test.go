package main

import (
	"testing"
	"time"
)

func TestPickSel(t *testing.T) {
	ids := []uint32{1, 2, 3}
	for _, c := range []struct {
		name           string
		ids            []uint32
		cur, want, got uint32
		old            int
	}{
		{"остаётся выбранный", ids, 2, 0, 2, 1},
		{"новый после создания", ids, 1, 3, 3, 0},
		{"удалили — встаём на соседний", []uint32{1, 3}, 2, 0, 3, 1},
		{"удалили последний — на новый последний", []uint32{1, 2}, 3, 0, 2, 2},
		{"пустой список", nil, 2, 0, 0, 1},
		{"первый в пустом раньше списке", []uint32{5}, 0, 0, 5, -1},
	} {
		if got := pickSel(c.ids, c.cur, c.want, c.old); got != c.got {
			t.Errorf("%s: %d, want %d", c.name, got, c.got)
		}
	}
}

func TestMoveSel(t *testing.T) {
	ids := []uint32{4, 7, 9}
	if got := moveSel(ids, 7, "down"); got != 9 {
		t.Errorf("down: %d", got)
	}
	if got := moveSel(ids, 9, "down"); got != 9 {
		t.Errorf("down at end: %d", got)
	}
	if got := moveSel(ids, 4, "up"); got != 4 {
		t.Errorf("up at top: %d", got)
	}
}

func TestHmsd(t *testing.T) {
	for _, c := range []struct {
		d    time.Duration
		want string
	}{
		{0, "00:00:00.0"},
		{99 * time.Millisecond, "00:00:00.0"}, // доли — вниз: ещё не прошло
		{100 * time.Millisecond, "00:00:00.1"},
		{61*time.Minute + 5*time.Second + 950*time.Millisecond, "01:01:05.9"},
	} {
		if got := hmsdString(c.d); got != c.want {
			t.Errorf("%v: %s, want %s", c.d, got, c.want)
		}
	}
}

func TestWindow(t *testing.T) {
	for _, c := range []struct {
		total, sel, n, from, to int
	}{
		{5, 0, 10, 0, 5},  // влезают все — без указателей
		{20, 0, 10, 0, 8}, // не влезают: 8 строк и два указателя
		{20, 10, 10, 6, 14},
		{20, 19, 10, 12, 20},
	} {
		if from, to := window(c.total, c.sel, c.n); from != c.from || to != c.to {
			t.Errorf("window(%d, %d, %d) = %d..%d, want %d..%d", c.total, c.sel, c.n, from, to, c.from, c.to)
		}
	}
}
