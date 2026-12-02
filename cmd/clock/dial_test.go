package main

import (
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
)

// В 12:00:00 все стрелки смотрят вверх: в верхней половине средних
// колонок есть точки, в нижней — только кольцо и метка шести.
func TestDial(t *testing.T) {
	rows := 10
	lines := strings.Split(ansi.Strip(dial(newModel().st, time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC), rows)), "\n")
	if len(lines) != rows {
		t.Fatalf("%d rows", len(lines))
	}
	for _, l := range lines {
		if n := len([]rune(l)); n != 2*rows {
			t.Fatalf("row width %d, want %d", n, 2*rows)
		}
	}
	mid := rows // средняя колонка
	if []rune(lines[rows/2-2])[mid-1] == ' ' && []rune(lines[rows/2-2])[mid] == ' ' {
		t.Fatal("no hand above the center at 12:00")
	}
	if []rune(lines[rows/2+2])[mid-1] != ' ' || []rune(lines[rows/2+2])[mid] != ' ' {
		t.Fatal("hand below the center at 12:00")
	}
}
