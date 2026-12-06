package main

import (
	"strings"

	tea "charm.land/bubbletea/v2"

	"magicos/internal/theme"
)

// swayKeys — имена клавиш Bubble Tea → имена клавиш sway (xkb). Буквы и
// цифры совпадают и сюда не входят.
var swayKeys = map[string]string{
	"printscreen": "Print", "pause": "Pause", "scrolllock": "Scroll_Lock",
	"insert": "Insert", "delete": "Delete", "home": "Home", "end": "End",
	"pgup": "Prior", "pgdown": "Next",
	"up": "Up", "down": "Down", "left": "Left", "right": "Right",
	"enter": "Return", "tab": "Tab", "space": "space", "menu": "Menu",
	"-": "minus", "=": "equal", ",": "comma", ".": "period", "/": "slash",
	";": "semicolon", "'": "apostrophe", "`": "grave", "[": "bracketleft",
	"]": "bracketright", "\\": "backslash",
}

// swayMods — модификаторы Bubble Tea → sway.
var swayMods = map[string]string{
	"ctrl": "Ctrl", "alt": "Alt", "shift": "Shift", "super": "Mod4", "meta": "Mod4",
}

// swayCombo — нажатое сочетание в виде sway («ctrl+shift+printscreen» →
// «Ctrl+Shift+Print»); ok=false — такую клавишу назначить нельзя (одни
// модификаторы, неизвестная клавиша). Клавиша — по месту на клавиатуре
// (theme.Key): на русской раскладке s — это ы.
func swayCombo(msg tea.KeyPressMsg) (string, bool) {
	parts := strings.Split(theme.Key(msg), "+")
	key := parts[len(parts)-1]
	if key == "" && len(parts) > 1 { // сама клавиша «+»
		return "", false
	}
	switch {
	case swayKeys[key] != "":
		key = swayKeys[key]
	case len(key) == 1 && (key[0] >= 'a' && key[0] <= 'z' || key[0] >= '0' && key[0] <= '9'):
	case len(key) >= 2 && len(key) <= 3 && key[0] == 'f' && key[1] >= '1' && key[1] <= '9':
		key = "F" + key[1:]
	default:
		return "", false
	}
	var mods []string
	for _, p := range parts[:len(parts)-1] {
		m, ok := swayMods[p]
		if !ok {
			return "", false
		}
		mods = append(mods, m)
	}
	return strings.Join(append(mods, key), "+"), true
}
