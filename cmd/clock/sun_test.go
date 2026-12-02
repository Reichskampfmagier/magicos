package main

import (
	"testing"
	"time"
)

// «+5026+03031» — Киев; бывает и с секундами.
func TestParseCoords(t *testing.T) {
	p, ok := parseCoords("+5026+03031")
	if !ok || p.lat < 50.43 || p.lat > 50.44 || p.lon < 30.51 || p.lon > 30.52 {
		t.Fatalf("kyiv %+v %v", p, ok)
	}
	p, ok = parseCoords("-334520+0705940")
	if !ok || p.lat > -33.75 || p.lat < -33.76 || p.lon < 70.99 || p.lon > 71 {
		t.Fatalf("seconds %+v %v", p, ok)
	}
}

// Киев, 24 ноября 2026: восход около 07:20, закат около 16:00 (по
// таблицам — 07:21 и 16:03). Шпицберген в декабре — полярная ночь.
func TestSunTimes(t *testing.T) {
	kyiv, err := time.LoadLocation("Europe/Kyiv")
	if err != nil {
		t.Skip("no tzdata")
	}
	rise, set, up := sunTimes(time.Date(2026, 11, 24, 12, 0, 0, 0, kyiv), geo{50.43, 30.52})
	near := func(got time.Time, h, m int) bool {
		want := time.Date(2026, 11, 24, h, m, 0, 0, kyiv)
		d := got.Sub(want)
		return up && d > -5*time.Minute && d < 5*time.Minute
	}
	if !near(rise, 7, 21) || !near(set, 16, 3) {
		t.Fatalf("rise %v set %v", rise, set)
	}
	if _, _, up := sunTimes(time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC), geo{78.22, 15.65}); up {
		t.Fatal("polar night has a sunrise")
	}
}
