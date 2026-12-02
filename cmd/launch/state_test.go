package main

import (
	"math"
	"testing"
	"time"
)

func TestSlotKeys(t *testing.T) {
	if slotKey(0) != "1" || slotKey(8) != "9" || slotKey(9) != "0" {
		t.Error("slot keys must be 1…9, 0")
	}
}

// Одно приложение — один слот; занятое место — замена.
func TestPin(t *testing.T) {
	var s state
	s.pin("a", 0)
	s.pin("b", 1)
	s.pin("a", 4) // переложили a
	if s.Slots[0] != "" || s.Slots[4] != "a" || s.slotOf("a") != 4 {
		t.Errorf("move: %q", s.Slots)
	}
	s.pin("c", 1) // заменили b
	if s.Slots[1] != "c" || s.slotOf("b") != -1 {
		t.Errorf("replace: %q", s.Slots)
	}
	s.unpin("c")
	if s.Slots[1] != "" {
		t.Errorf("unpin: %q", s.Slots)
	}
	if s.slotOf("") != -1 {
		t.Error("empty id is in no slot")
	}
}

func TestFrecency(t *testing.T) {
	var s state
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	s.launched("a", now)
	s.launched("a", now)
	if got := s.score("a", now); got != 2 {
		t.Errorf("score = %v, want 2", got)
	}
	if got := s.score("a", now.Add(HalfLife)); math.Abs(got-1) > 1e-9 {
		t.Errorf("after half-life = %v, want 1", got)
	}
	// Давний частый — ниже недавнего редкого, когда прошло достаточно.
	s.launched("b", now.Add(3*HalfLife))
	if s.score("a", now.Add(3*HalfLife)) >= s.score("b", now.Add(3*HalfLife)) {
		t.Error("old launches must fade")
	}
}

func TestStateSaveLoad(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	var s state
	s.pin("firefox.desktop", 0)
	s.launched("firefox.desktop", time.Now())
	if err := s.save(); err != nil {
		t.Fatal(err)
	}
	got, err := loadState()
	if err != nil || got.Slots[0] != "firefox.desktop" || got.Launches["firefox.desktop"].Score != 1 {
		t.Errorf("load: %+v %v", got, err)
	}
}

func TestStateMissing(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	s, err := loadState()
	if err != nil || s.Slots != ([NSlots]string{}) {
		t.Errorf("missing file: %+v %v", s, err)
	}
}
