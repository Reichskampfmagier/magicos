package theme

import tea "charm.land/bubbletea/v2"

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
