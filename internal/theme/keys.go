package theme

import (
	"strings"
	"unicode"

	tea "charm.land/bubbletea/v2"
)

// Клавиши работают на любой раскладке: q — это клавиша, где на английской
// раскладке q, даже если сейчас включена русская (й).
//
// Как это устроено:
//  1. Терминалы с протоколом клавиатуры kitty (kitty, foot, WezTerm, Ghostty…)
//     сами сообщают, какая это клавиша на стандартной раскладке, — это
//     включает Keyboard.
//  2. Для остальных терминалов — запасной вариант: буквы кириллических
//     раскладок (русская, украинская) переводятся в латинские по месту
//     на клавиатуре.

// Keyboard — что попросить у терминала. Утилита ставит это в каждый View:
//
//	v.KeyboardEnhancements = theme.Keyboard
var Keyboard = tea.KeyboardEnhancements{
	ReportEventTypes:           true, // сообщать и об отпускании клавиши (подсказки по h)
	ReportAlternateKeys:        true, // сообщать клавишу на стандартной раскладке
	ReportAllKeysAsEscapeCodes: true, // и для обычных букв тоже

	// Сообщать и сам напечатанный текст. Без этого текст угадывает
	// библиотека и ошибается: Shift на русской раскладке даёт «a» вместо
	// «Ф» (она путает заглавную букву с клавишей на стандартной раскладке).
	// Текст нужен полям ввода (EditText).
	ReportAssociatedText: true,
}

// Key — имя нажатой клавиши для сравнения в утилите («q», «ctrl+c», «up»),
// одинаковое на любой раскладке. Буква с Shift — всегда «shift+d», какой
// бы её ни прислал терминал: «D», «shift+d» или заглавную русскую «В».
func Key(msg tea.KeyPressMsg) string {
	k := tea.Key(msg)
	shift := unicode.IsUpper(k.Code) // старые терминалы шлют просто заглавную
	switch {
	case k.BaseCode != 0 && k.BaseCode != k.Code:
		k.Code = k.BaseCode
	case cyrillic[k.Code] != 0:
		k.Code = cyrillic[k.Code]
	case !unicode.IsLetter(k.Code):
		return msg.String()
	}
	if unicode.IsLetter(k.Code) {
		k.Code = unicode.ToLower(k.Code)
		if shift {
			k.Mod |= tea.ModShift
		}
	}
	k.Text = ""
	k.ShiftedCode = 0
	return k.String()
}

// cyrillic — буква кириллической раскладки → латинская на той же клавише
// (ЙЦУКЕН → QWERTY). Русская и украинская раскладки.
var cyrillic = map[rune]rune{
	'й': 'q', 'ц': 'w', 'у': 'e', 'к': 'r', 'е': 't', 'н': 'y', 'г': 'u', 'ш': 'i', 'щ': 'o', 'з': 'p', 'х': '[', 'ъ': ']', 'ї': ']',
	'ф': 'a', 'ы': 's', 'і': 's', 'в': 'd', 'а': 'f', 'п': 'g', 'р': 'h', 'о': 'j', 'л': 'k', 'д': 'l', 'ж': ';', 'э': '\'', 'є': '\'',
	'я': 'z', 'ч': 'x', 'с': 'c', 'м': 'v', 'и': 'b', 'т': 'n', 'ь': 'm', 'б': ',', 'ю': '.',
	'ё': '`', 'ґ': '`',
	'Й': 'q', 'Ц': 'w', 'У': 'e', 'К': 'r', 'Е': 't', 'Н': 'y', 'Г': 'u', 'Ш': 'i', 'Щ': 'o', 'З': 'p',
	'Ф': 'a', 'Ы': 's', 'І': 's', 'В': 'd', 'А': 'f', 'П': 'g', 'Р': 'h', 'О': 'j', 'Л': 'k', 'Д': 'l',
	'Я': 'z', 'Ч': 'x', 'С': 'c', 'М': 'v', 'И': 'b', 'Т': 'n', 'Ь': 'm',
}

// LatinOf — латинская буква (знак) на той же клавише, что кириллическая r
// (ЙЦУКЕН → QWERTY). ok — r есть в таблице.
func LatinOf(r rune) (rune, bool) {
	l, ok := cyrillic[r]
	return l, ok
}

// CyrillicOf — строчная кириллическая буква на той же клавише, что
// латинская r (QWERTY → ЙЦУКЕН, русская раскладка). ok — такая клавиша есть.
func CyrillicOf(r rune) (rune, bool) {
	c, ok := latin[unicode.ToLower(r)]
	return c, ok
}

// latin — обратная таблица: латинская → русская строчная. Украинские
// буквы на тех же клавишах (і, ї, є, ґ) не берутся: обратно — русская.
var latin = func() map[rune]rune {
	m := map[rune]rune{}
	for c, l := range cyrillic {
		if unicode.IsLower(c) && !strings.ContainsRune("іїєґ", c) {
			m[l] = c
		}
	}
	return m
}()
