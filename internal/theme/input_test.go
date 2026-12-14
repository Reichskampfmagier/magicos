package theme

import (
	"testing"

	tea "charm.land/bubbletea/v2"
)

func TestEditText(t *testing.T) {
	press := func(k tea.Key) tea.KeyPressMsg { return tea.KeyPressMsg(k) }
	text := []rune("ча")
	text, ok := EditText(press(tea.Key{Code: 'й', Text: "й"}), text, 4)
	if !ok || string(text) != "чай" {
		t.Fatalf("type: %q %v", string(text), ok)
	}
	text, _ = EditText(press(tea.Key{Code: 'x', Text: "x"}), text, 4)
	text, _ = EditText(press(tea.Key{Code: 'y', Text: "y"}), text, 4) // больше 4 — не влезает
	if string(text) != "чайx" {
		t.Fatalf("limit: %q", string(text))
	}
	text, _ = EditText(press(tea.Key{Code: tea.KeyBackspace}), text, 4)
	if string(text) != "чай" {
		t.Fatalf("backspace: %q", string(text))
	}
	for _, mod := range []tea.KeyMod{tea.ModCtrl, tea.ModAlt} {
		got, ok := EditText(press(tea.Key{Code: tea.KeyBackspace, Mod: mod}), []rune("чай"), 4)
		if !ok || len(got) != 0 {
			t.Fatalf("clear with %v: %q", mod, string(got))
		}
	}
	if _, ok := EditText(press(tea.Key{Code: tea.KeyEnter}), text, 4); ok {
		t.Fatal("enter is not for the field")
	}
}

// EditCaret: те же правила, что у EditText, плюс каретка на pos —
// ←/→ двигают её, знак вставляется и стирается на месте каретки.
func TestEditCaret(t *testing.T) {
	press := func(k tea.Key) tea.KeyPressMsg { return tea.KeyPressMsg(k) }
	// знак вставляется на месте каретки, а не в конец
	text, pos, ok := EditCaret(press(tea.Key{Code: 'x', Text: "x"}), []rune("ac"), 1, 8)
	if !ok || string(text) != "axc" || pos != 2 {
		t.Fatalf("insert at caret: %q pos %d ok %v", string(text), pos, ok)
	}
	// ←/→ двигают каретку; зажата в концах текста
	if _, p, _ := EditCaret(press(tea.Key{Code: tea.KeyLeft}), text, pos, 8); p != 1 {
		t.Fatalf("left: pos %d, want 1", p)
	}
	if _, p, _ := EditCaret(press(tea.Key{Code: tea.KeyLeft}), text, 0, 8); p != 0 {
		t.Fatalf("left at start: pos %d, want 0", p)
	}
	if _, p, _ := EditCaret(press(tea.Key{Code: tea.KeyRight}), text, 99, 8); p != len(text) {
		t.Fatalf("right clamped: pos %d, want %d", p, len(text))
	}
	// Backspace стирает знак перед кареткой; на начале — ничего
	text, pos, _ = EditCaret(press(tea.Key{Code: tea.KeyBackspace}), text, pos, 8)
	if string(text) != "ac" || pos != 1 {
		t.Fatalf("backspace at caret: %q pos %d", string(text), pos)
	}
	if text, pos, _ = EditCaret(press(tea.Key{Code: tea.KeyBackspace}), text, 0, 8); string(text) != "ac" || pos != 0 {
		t.Fatalf("backspace at start: %q pos %d", string(text), pos)
	}
	// Ctrl+Backspace стирает всё; предел длины — как у EditText
	if text, pos, _ = EditCaret(press(tea.Key{Code: tea.KeyBackspace, Mod: tea.ModCtrl}), []rune("xyz"), 2, 8); len(text) != 0 || pos != 0 {
		t.Fatalf("ctrl+backspace: %q pos %d", string(text), pos)
	}
	if text, pos, _ = EditCaret(press(tea.Key{Code: 'y', Text: "y"}), []rune("abc"), 3, 3); len(text) != 3 || pos != 3 {
		t.Fatalf("limit: %q pos %d", string(text), pos)
	}
	if _, _, ok := EditCaret(press(tea.Key{Code: tea.KeyEnter}), []rune("a"), 0, 8); ok {
		t.Fatal("enter is not for the field")
	}
}
