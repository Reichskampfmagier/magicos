package main

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"magicos/internal/theme"
)

// У подписей нижней линии отступы одинаковые — по пробелу с каждой
// стороны; короткий режим добирается линией, и позиция стоит там же, где
// у самого длинного режима.
func TestStatusSpacing(t *testing.T) {
	m := model{st: theme.New(), scr: newScreen(), file: "заметка.md", pos: [2]int{1, 1}}
	at := map[bool]int{}
	for _, write := range []bool{true, false} {
		m.set.Write = write
		left, _ := m.statusItems(m.st)
		line := ansi.Strip(items(m.st, left, nil, 60))
		if strings.Contains(line, "  ") {
			t.Errorf("двойной пробел: %q", line)
		}
		at[write] = ansi.StringWidth(line[:strings.Index(line, "1:1")])
	}
	if at[true] != at[false] {
		t.Errorf("позиция прыгает: %v", at)
	}
}
