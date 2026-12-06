package main

import (
	"errors"
	"testing"
	"time"
)

func TestRunUsage(t *testing.T) {
	for _, args := range [][]string{
		nil,
		{"replay"},
		{"replay", "maybe", "HDMI-A-1"},
		{"save", "extra"},
		{"run", "record"},
		{"run", "shot", "HDMI-A-1"},
		{"record"},
		{"record", "pause", "HDMI-A-1"},
		{"shot"},
		{"shot", "area", "x"},
		{"saved", "/f"},
	} {
		if err := run(args); !errors.Is(err, errUsage) {
			t.Errorf("run(%q) = %v, want usage", args, err)
		}
	}
}

func TestBadMonitorName(t *testing.T) {
	for _, args := range [][]string{
		{"replay", "on", "a b"},
		{"run", "replay", "../x"},
		{"run", "record", "a/b"},
		{"record", "start", "a b"},
	} {
		if err := run(args); err == nil || errors.Is(err, errUsage) {
			t.Errorf("run(%q) = %v, want name error", args, err)
		}
	}
}

func TestShotFile(t *testing.T) {
	now := time.Date(2026, 12, 6, 9, 5, 7, 0, time.Local)
	taken := map[string]bool{"/p/Area_2026-12-06_09-05-07.png": true, "/p/Area_2026-12-06_09-05-07_2.png": true}
	got := shotFile("/p", "Area", now, func(p string) bool { return taken[p] })
	if got != "/p/Area_2026-12-06_09-05-07_3.png" {
		t.Errorf("shotFile = %q", got)
	}
	if got := shotFile("/p", "Full", now, func(string) bool { return false }); got != "/p/Full_2026-12-06_09-05-07.png" {
		t.Errorf("shotFile = %q", got)
	}
}
