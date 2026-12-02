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
