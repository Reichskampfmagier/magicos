package main

import (
	"errors"
	"testing"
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
