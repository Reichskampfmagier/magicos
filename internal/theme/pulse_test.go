package theme

import (
	"testing"
	"time"
)

// at — момент через ms миллисекунд после начала какой-то секунды.
func at(ms int) time.Time { return time.UnixMilli(int64(1_000_000_000 + ms)) }

func TestFlash(t *testing.T) {
	for _, c := range []struct {
		ms              int
		alert, progress bool
	}{
		{0, true, true},
		{249, true, true},
		{250, false, true}, // внимание гаснет каждые четверть секунды
		{499, false, true},
		{500, true, false}, // процесс — каждые полсекунды
		{750, false, false},
		{1000, true, true},
	} {
		if got := flashOn(at(c.ms), AlertHalf); got != c.alert {
			t.Errorf("alert at %d = %v", c.ms, got)
		}
		if got := flashOn(at(c.ms), ProgressHalf); got != c.progress {
			t.Errorf("progress at %d = %v", c.ms, got)
		}
	}
}

func TestBlink(t *testing.T) {
	var none time.Time
	for _, c := range []struct {
		ms     int
		picked time.Time
		on     bool
	}{
		{0, none, false},   // начало секунды — гаснет
		{199, none, false}, //
		{200, none, true},  // и снова горит
		{999, none, true},
		{500, at(450), false},  // поле только что выбрали — гаснет
		{649, at(450), false},  //
		{650, at(450), true},   // через BlinkOff снова горит
		{1000, at(450), true},  // начало секунды часов не гасит: ритм от выбора
		{1100, at(450), true},  //
		{1450, at(450), false}, // гаснет через секунду после выбора
		{1650, at(450), true},  //
		{500, at(600), false},  // кадр ещё старый, а поле уже выбрано
	} {
		if got := blinkOn(at(c.ms), c.picked); got != c.on {
			t.Errorf("blink at %d (picked %v) = %v", c.ms, c.picked, got)
		}
	}
}

func TestFrameDivides(t *testing.T) {
	for _, d := range []time.Duration{AlertHalf, ProgressHalf, SlowHalf, BlinkPeriod, BlinkOff} {
		if d%PulseFrame != 0 {
			t.Errorf("%v не делится на PulseFrame", d)
		}
	}
}

func TestSuperscript(t *testing.T) {
	for n, want := range map[int]string{0: "⁰", 5: "⁵", 12: "¹²", -1: ""} {
		if got := Superscript(n); got != want {
			t.Fatalf("Superscript(%d) = %q, want %q", n, got, want)
		}
	}
}

// Появившийся знак сначала тусклый, потом горит и больше не гаснет.
func TestAppeared(t *testing.T) {
	since := time.Unix(100, 0)
	for d := time.Duration(0); d < 2*time.Second; d += PulseFrame {
		if got := Appeared(since.Add(d), since); got != (d >= AppearDim) {
			t.Fatalf("%v: горит %v", d, got)
		}
	}
}
