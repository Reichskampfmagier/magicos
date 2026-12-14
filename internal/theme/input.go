package theme

import (
	"slices"

	tea "charm.land/bubbletea/v2"
)

// Текстовые поля — одинаково во всех утилитах:
//   - буквы в поле — просто буквы, а не команды;
//   - Backspace стирает последний знак;
//   - Ctrl+Backspace или Alt+Backspace стирает всё;
//   - если сохранить пустое поле, значение удаляется (например, имя).
// Enter (сохранить) и Esc (отменить) утилита обрабатывает сама.

// EditText правит текст поля по нажатой клавише. limit — самая большая
// длина в знаках. ok — клавиша относится к полю (иначе текст не менялся).
func EditText(msg tea.KeyPressMsg, text []rune, limit int) (out []rune, ok bool) {
	switch Key(msg) {
	case "backspace":
		if n := len(text); n > 0 {
			text = text[:n-1]
		}
		return text, true
	case "ctrl+backspace", "alt+backspace":
		return text[:0], true
	}
	if msg.Text == "" || msg.Mod&(tea.ModCtrl|tea.ModAlt) != 0 {
		return text, false
	}
	text = append(text, []rune(msg.Text)...)
	return text[:min(len(text), limit)], true
}

// EditCaret — та же правка, что EditText, но с кареткой, которая ходит
// ←/→: pos — индекс следующего знака (место вставки), зажат в длине
// текста. Буквы вставляются на месте каретки, Backspace стирает знак
// перед кареткой. Возвращает новый текст, новую позицию каретки и ok.
func EditCaret(msg tea.KeyPressMsg, text []rune, pos int, limit int) (out []rune, newPos int, ok bool) {
	pos = min(max(pos, 0), len(text))
	switch Key(msg) {
	case "left":
		return text, max(pos-1, 0), true
	case "right":
		return text, min(pos+1, len(text)), true
	case "backspace":
		if pos > 0 {
			text = append(text[:pos-1], text[pos:]...)
			pos--
		}
		return text, pos, true
	case "ctrl+backspace", "alt+backspace":
		return text[:0], 0, true
	}
	if msg.Text == "" || msg.Mod&(tea.ModCtrl|tea.ModAlt) != 0 {
		return text, pos, false
	}
	r := []rune(msg.Text)
	text = slices.Insert(text, pos, r...)
	if len(text) > limit {
		text = text[:limit]
	}
	return text, min(pos+len(r), len(text)), true
}
