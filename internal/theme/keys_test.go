package theme

import (
	"testing"

	tea "charm.land/bubbletea/v2"

	uv "github.com/charmbracelet/ultraviolet"
)

// Так kitty сообщает Shift+ф на русской раскладке: клавиша «ф» (1092),
// с Shift — «Ф» (1060), на стандартной раскладке — «a» (97); модификатор
// 2 — Shift. С ReportAssociatedText в конце ещё и сам текст — «Ф».
func TestShiftedCyrillicText(t *testing.T) {
	decode := func(seq string) uv.KeyPressEvent {
		var d uv.EventDecoder
		_, ev := d.Decode([]byte(seq))
		k, ok := ev.(uv.KeyPressEvent)
		if !ok {
			t.Fatalf("%q: %T", seq, ev)
		}
		return k
	}
	// Без текста библиотека ошибается — ради этого и нужен ReportAssociatedText.
	if k := decode("\x1b[1092:1060:97;2u"); k.Text == "Ф" {
		t.Log("библиотеку исправили: ReportAssociatedText можно и не просить")
	}
	if k := decode("\x1b[1092:1060:97;2;1060u"); k.Text != "Ф" {
		t.Fatalf("с текстом: %q, want Ф", k.Text)
	}
	if !Keyboard.ReportAssociatedText {
		t.Fatal("Keyboard должен просить у терминала текст")
	}
}

// Одна и та же клавиша — одно имя, как бы её ни прислал терминал.
func TestKeyNames(t *testing.T) {
	for _, c := range []struct {
		name string
		k    tea.KeyPressMsg
		want string
	}{
		{"q", tea.KeyPressMsg{Code: 'q', Text: "q"}, "q"},
		{"й на русской (kitty)", tea.KeyPressMsg{Code: 'й', BaseCode: 'q', Text: "й"}, "q"},
		{"й на русской (старый)", tea.KeyPressMsg{Code: 'й', Text: "й"}, "q"},
		{"Shift+d (kitty)", tea.KeyPressMsg{Code: 'd', ShiftedCode: 'D', Mod: tea.ModShift, Text: "D"}, "shift+d"},
		{"Shift+в (kitty)", tea.KeyPressMsg{Code: 'в', ShiftedCode: 'В', BaseCode: 'd', Mod: tea.ModShift, Text: "В"}, "shift+d"},
		{"D (старый)", tea.KeyPressMsg{Code: 'D', Text: "D"}, "shift+d"},
		{"В (старый)", tea.KeyPressMsg{Code: 'В', Text: "В"}, "shift+d"},
		{"ctrl+c", tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl}, "ctrl+c"},
		{"enter", tea.KeyPressMsg{Code: tea.KeyEnter}, "enter"},
		{"alt+up", tea.KeyPressMsg{Code: tea.KeyUp, Mod: tea.ModAlt}, "alt+up"},
		{"цифра", tea.KeyPressMsg{Code: '7', Text: "7"}, "7"},
	} {
		if got := Key(c.k); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

func TestLayoutTables(t *testing.T) {
	for c, l := range map[rune]rune{'ф': 'a', 'Ф': 'a', 'х': '[', 'ы': 's', 'і': 's'} {
		if got, ok := LatinOf(c); !ok || got != l {
			t.Errorf("LatinOf(%q) = %q", c, got)
		}
	}
	for l, c := range map[rune]rune{'a': 'ф', 'A': 'ф', 's': 'ы', ']': 'ъ', '\'': 'э', '`': 'ё', ',': 'б'} {
		if got, ok := CyrillicOf(l); !ok || got != c {
			t.Errorf("CyrillicOf(%q) = %q, want %q", l, got, c)
		}
	}
	if _, ok := CyrillicOf('1'); ok {
		t.Error("digits are the same in both layouts")
	}
}
