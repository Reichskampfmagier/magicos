package main

import (
	"strings"
	"unicode"

	tea "charm.land/bubbletea/v2"
)

// Клавиши в нотации Neovim (:help key-notation): «a», «<CR>», «<C-w>»,
// «<M-S-Left>». Набранный текст уходит как есть («<» — как «<lt>»),
// остальное — по имени клавиши с модификаторами.

// nvimNames — клавиши, у которых в Neovim своё имя.
var nvimNames = map[rune]string{
	tea.KeyEnter:     "CR",
	tea.KeyEscape:    "Esc",
	tea.KeyBackspace: "BS",
	tea.KeyTab:       "Tab",
	tea.KeySpace:     "Space",
	tea.KeyDelete:    "Del",
	tea.KeyInsert:    "Insert",
	tea.KeyUp:        "Up",
	tea.KeyDown:      "Down",
	tea.KeyLeft:      "Left",
	tea.KeyRight:     "Right",
	tea.KeyHome:      "Home",
	tea.KeyEnd:       "End",
	tea.KeyPgUp:      "PageUp",
	tea.KeyPgDown:    "PageDown",
	tea.KeyKpEnter:   "kEnter",
	tea.KeyF1:        "F1",
	tea.KeyF2:        "F2",
	tea.KeyF3:        "F3",
	tea.KeyF4:        "F4",
	tea.KeyF5:        "F5",
	tea.KeyF6:        "F6",
	tea.KeyF7:        "F7",
	tea.KeyF8:        "F8",
	tea.KeyF9:        "F9",
	tea.KeyF10:       "F10",
	tea.KeyF11:       "F11",
	tea.KeyF12:       "F12",
	'<':              "lt",
	'\\':             "Bslash",
	'|':              "Bar",
}

// nvimKey — клавиша k в нотации Neovim; "" — такой клавиши Neovim не
// знает (например, одиночный Shift).
func nvimKey(k tea.Key) string {
	ctrl := k.Mod&tea.ModCtrl != 0
	alt := k.Mod&tea.ModAlt != 0
	super := k.Mod&tea.ModSuper != 0
	shift := k.Mod&tea.ModShift != 0

	// Набранный текст без Ctrl, Alt и Super — как есть: Shift уже в нём
	// («A», «Ф», «!»). Enter, Tab и Backspace иногда приходят с текстом
	// («\r», «\t») — они уходят по имени.
	if k.Text != "" && !ctrl && !alt && !super && !strings.ContainsFunc(k.Text, unicode.IsControl) {
		return strings.ReplaceAll(k.Text, "<", "<lt>")
	}

	code := k.Code
	// С Ctrl и Alt — клавиша на стандартной раскладке: Ctrl+ч — это <C-x>.
	if (ctrl || alt || super) && k.BaseCode != 0 && k.BaseCode != code {
		code = k.BaseCode
	}
	name, special := nvimNames[code]
	switch {
	case special:
	case code < 0x20 || code == 0x7f || (code >= 0xE000 && code <= 0xF8FF) || code > unicode.MaxRune:
		return "" // управляющие и служебные коды без имени (модификатор сам по себе)
	case unicode.IsLetter(code) && shift:
		// Буква с Shift — заглавная: <C-S-a> Neovim понимает хуже, чем <C-A>.
		name, shift = string(unicode.ToUpper(code)), false
		if ctrl {
			shift = true // <C-S-A>: Ctrl+Shift+буква отличается от Ctrl+буквы
		}
	case k.ShiftedCode != 0 && shift:
		name, shift = string(k.ShiftedCode), false // Alt+Shift+1 — <M-!>
		if n, ok := nvimNames[k.ShiftedCode]; ok {
			name = n
		}
	default:
		name = string(code)
	}

	var mods string
	if ctrl {
		mods += "C-"
	}
	if shift {
		mods += "S-"
	}
	if alt {
		mods += "M-"
	}
	if super {
		mods += "D-"
	}
	if mods == "" && !special {
		return name
	}
	return "<" + mods + name + ">"
}
