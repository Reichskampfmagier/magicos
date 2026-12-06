package main

import (
	"strings"
	"testing"

	"magicos/internal/theme"
)

// Спутник — справа в секции image на обе строки, если влезает; тесно или
// графики нет — секция без него.
func TestSatIndicator(t *testing.T) {
	m := kittyModel(160, 40)
	cols := satCols(m.gfx.cw, m.gfx.ch)
	rows := m.section(m.st, secImage, 40)
	if len(rows) != TopH {
		t.Fatalf("rows %d", len(rows))
	}
	for r := range rows {
		if !strings.HasSuffix(rows[r], theme.PlaceholderCells(SatIndID, r, 0, cols)) {
			t.Errorf("row %d without the satellite: %q", r, rows[r])
		}
	}
	if rows := m.section(m.st, secImage, 10); strings.Contains(strings.Join(rows, ""), theme.PlaceholderCells(SatIndID, 0, 0, cols)) {
		t.Errorf("satellite in a narrow section")
	}
	plain := sized(settings{}, 160, 40)
	if rows := plain.section(plain.st, secImage, 40); strings.Contains(strings.Join(rows, ""), theme.PlaceholderCells(SatIndID, 0, 0, 5)) {
		t.Errorf("satellite without graphics")
	}
	// Цвет — состояние снимка: режим map — серый.
	if c, _ := satColors(m.st, theme.Inactive); c != m.st.Gray[0] {
		t.Errorf("inactive color %v", c)
	}
}
