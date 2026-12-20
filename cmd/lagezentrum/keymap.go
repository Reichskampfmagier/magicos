package main

import (
	"unicode"

	tea "charm.land/bubbletea/v2"

	"magicos/internal/theme"
)

// Команды Neovim в любой раскладке. В командных режимах (обычный,
// выделение, ожидание оператора) буква — это команда, и важна клавиша, а
// не знак на ней: «о» на русской раскладке — это j. Клавишу стандартной
// раскладки сообщает протокол клавиатуры kitty (BaseCode); без него —
// таблица ЙЦУКЕН → QWERTY из theme. Во вставке, командной строке, замене
// и select буквы — текст и уходят как набраны.
//
// Исключение — аргумент f, F, t, T и r: это знак текста («fв» ищет «в»),
// он уходит как набран. Регистры и метки ("a, ma, 'a, @a, qa) — латинские
// буквы, их клавиша переводится как обычно.
//
// Режим Neovim известен по событию mode_change, а оно приходит после
// клавиши. Поэтому :, / и ? сразу считаются началом командной строки, не
// дожидаясь ответа: буквы, набранные следом, — уже текст. Остальное
// событие догоняет раньше, чем успевает следующая клавиша.

// usShift — знак с Shift на стандартной (американской) раскладке.
var usShift = map[rune]rune{
	'1': '!', '2': '@', '3': '#', '4': '$', '5': '%', '6': '^', '7': '&', '8': '*', '9': '(', '0': ')',
	'-': '_', '=': '+', '[': '{', ']': '}', '\\': '|', ';': ':', '\'': '"', ',': '<', '.': '>', '/': '?', '`': '~',
}

// argKeys — команды обычного режима, за которыми идёт знак текста.
var argKeys = map[string]bool{"f": true, "F": true, "t": true, "T": true, "r": true}

// commandMode — Neovim в командном режиме: буквы — команды.
func (s *screen) commandMode() bool {
	if s == nil {
		return false
	}
	switch modeWord(s.mode) {
	case "normal", "visual":
		return true
	}
	return false
}

// baseKey — набранный знак k как знак стандартной раскладки на той же
// клавише (с Shift — его верхний знак). Сочетания с Ctrl и Alt не трогает:
// их nvimKey и так берёт по стандартной раскладке.
func baseKey(k tea.Key) tea.Key {
	if k.Text == "" || k.Mod&(tea.ModCtrl|tea.ModAlt|tea.ModSuper) != 0 {
		return k
	}
	typed := []rune(k.Text)
	if len(typed) != 1 {
		return k
	}
	shift := k.Mod&tea.ModShift != 0 || unicode.IsUpper(typed[0])
	b := k.BaseCode
	if b == 0 { // терминал без протокола kitty — по таблице
		l, ok := theme.LatinOf(typed[0])
		if !ok {
			return k
		}
		b = l
	}
	ch := b
	if shift {
		switch {
		case unicode.IsLetter(b):
			ch = unicode.ToUpper(b)
		case usShift[b] != 0:
			ch = usShift[b]
		}
	}
	if ch == typed[0] {
		return k
	}
	return tea.Key{Code: ch, Text: string(ch)}
}

// keysFor — клавиша msg в нотации Neovim с учётом режима и аргумента
// f/t/r; arg — следующая клавиша будет аргументом.
func (m model) keysFor(msg tea.KeyPressMsg) (keys string, arg bool) {
	k := tea.Key(msg)
	cmd := m.scr.commandMode()
	if cmd && !m.argNext {
		k = baseKey(k)
	}
	keys = nvimKey(k)
	if cmd && !m.argNext {
		switch keys {
		case ":", "/", "?":
			m.scr.mode = "cmdline_normal" // до ответа Neovim
		}
	}
	return keys, cmd && !m.argNext && argKeys[keys]
}
