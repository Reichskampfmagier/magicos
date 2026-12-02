package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	tea "charm.land/bubbletea/v2"

	"magicos/internal/theme"
)

// Меню P — ключи доступа к источникам снимков. Пункт на источник:
// ● ключ есть, ○ нет. Enter или F — ввести ключ (в поле — точки, вставка
// из буфера работает), Enter — сохранить, пустое — удалить; X — вопрос
// «delete?», потом Enter. Ключи пишутся в KeysFile с правами 600 и сразу
// идут в дело.

// KeyMax — длина ключа, в знаках (ключи ArcGIS — около сотни).
const KeyMax = 512

// keyItems — источники с ключами: буква пункта и имя.
var keyItems = []struct{ key, name string }{{"e", "esri"}, {"s", "sentinel"}}

// keysUI — меню P: поле ключа и вопрос у строки.
type keysUI struct {
	editing bool
	text    []rune
	picked  time.Time
	ask     string
	keys    keys  // что сейчас в файле
	err     error // файл ключей не читается
}

// keyOf — ключ пункта i.
func (k keys) keyOf(i int) string {
	switch keyItems[i].name {
	case "esri":
		return k.Esri
	case "sentinel":
		return k.Sentinel
	}
	return ""
}

// withKey — ключи с ключом пункта i = v.
func (k keys) withKey(i int, v string) keys {
	switch keyItems[i].name {
	case "esri":
		k.Esri = v
	case "sentinel":
		k.Sentinel = v
	}
	return k
}

// saveKeys — ключи в KeysFile с правами 600 (атомарно: временный файл
// создаётся сразу с 600).
func saveKeys(k keys) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	data, err := json.MarshalIndent(k, "", "\t")
	if err != nil {
		return err
	}
	path := filepath.Join(home, KeysFile)
	if err := writeFile(path, append(data, '\n')); err != nil {
		return err
	}
	return os.Chmod(path, 0o600)
}

// keysSavedMsg — ключи записаны (err — не вышло).
type keysSavedMsg struct {
	k   keys
	err error
}

// openKeys — меню P: ключи — свежие из файла.
func (m model) openKeys() model {
	m = m.openMenu(menuKeys)
	m.ky.keys, m.ky.err = loadKeys()
	return m
}

// setKey — ключ пункта i = v ("" — удалить): записать в фоне.
func (m model) setKey(i int, v string) tea.Cmd {
	k := m.ky.keys.withKey(i, v)
	return func() tea.Msg { return keysSavedMsg{k, saveKeys(k)} }
}

// keysSaved — ключи записаны: источник снимков — с новым ключом, тайлы
// перерисуются.
func (m model) keysSaved(msg keysSavedMsg) model {
	if msg.err != nil {
		m.err = "keys: " + msg.err.Error()
		return m
	}
	m.ky.keys, m.ky.err = msg.k, nil
	m.im = newImagery(m.set, msg.k, nil)
	m.keys = msg.k
	m.s2.im = nil
	m = m.setS2Date(m.s2.date) // тайлы Sentinel — с новым ID
	m.isrc = source{}
	if m.mode != modeMap {
		m.tiles.restyle()
	}
	return m
}

// keysKey — клавиша в меню P; false — пусть обработает общее меню.
func (m model) keysKey(msg tea.KeyPressMsg, k string) (model, tea.Cmd, bool) {
	i := m.menuSel
	if m.ky.editing {
		switch k {
		case "enter":
			m.ky.editing = false
			return m, m.setKey(i, strings.TrimSpace(string(m.ky.text))), true
		case "esc":
			m.ky.editing = false
			return m, nil, true
		}
		if t, ok := theme.EditText(msg, m.ky.text, KeyMax); ok {
			m.ky.text = t
		}
		return m, nil, true // в поле — только поле
	}
	if m.ky.ask != "" {
		switch k {
		case "enter":
			m.ky.ask = ""
			return m, m.setKey(i, ""), true
		case "esc", "backspace":
			m.ky.ask = ""
			return m, nil, true
		case "x":
			return m, nil, true
		}
		m.ky.ask = ""
	}
	switch k {
	case "enter", "f":
		m.ky.editing, m.ky.picked, m.ky.text = true, time.Now(), nil // старый ключ не показывается
		return m, m.keepPulsing(), true
	case "x":
		if m.ky.keys.keyOf(i) != "" {
			m.ky.ask = "delete?"
		}
		return m, nil, true
	}
	for j, it := range keyItems {
		if k == it.key || k == "shift+"+it.key {
			m.menuSel = j
			return m, nil, true
		}
	}
	return m, nil, false
}

// keysPaste — вставка из буфера в поле ключа: первая строка, без пробелов.
func (m model) keysPaste(text string) model {
	if m.menu != menuKeys || !m.ky.editing {
		return m
	}
	line := strings.SplitN(text, "\n", 2)[0]
	r := []rune(strings.Map(func(c rune) rune {
		if unicode.IsSpace(c) {
			return -1
		}
		return c
	}, line))
	m.ky.text = append(m.ky.text, r...)
	m.ky.text = m.ky.text[:min(len(m.ky.text), KeyMax)]
	return m
}

// KeyDots — сколько точек показывать в поле ключа, не больше.
const KeyDots = 24

// keysItems — пункты меню P.
func (m model) keysItems() []menuItem {
	out := make([]menuItem, len(keyItems))
	for i, it := range keyItems {
		v := m.ky.keys.keyOf(i)
		item := menuItem{key: it.key, name: it.name, on: v != ""}
		switch {
		case m.ky.err != nil:
			item.note = m.ky.err.Error()
		case v != "":
			item.note = "set"
		default:
			item.note = "not set"
		}
		if it.name == "esri" && m.set.ImageryURL != "" && m.ky.err == nil {
			item.note += " · own URL in use"
		}
		if i == m.menuSel {
			switch {
			case m.ky.editing:
				item.name += "  " + strings.Repeat("•", min(len(m.ky.text), KeyDots))
				item.field, item.picked, item.note = true, m.ky.picked, ""
			case m.ky.ask != "":
				item.ask, item.note = m.ky.ask, ""
			}
		}
		out[i] = item
	}
	return out
}

// keysHints — подсказки меню P.
func (m model) keysHints() []theme.KeyHint {
	switch {
	case m.ky.editing:
		return []theme.KeyHint{{Key: "enter", Do: "save"}, {Key: "ctrl+⌫", Do: "clear"}, {Key: "esc", Do: "cancel"}}
	case m.ky.ask != "":
		return []theme.KeyHint{{Key: "enter", Do: "delete"}, {Key: "esc", Do: "keep"}}
	}
	return []theme.KeyHint{{Key: "↑↓", Do: "move"}, {Key: "enter", Do: "enter key"}, {Key: "x", Do: "delete"}, {Key: "esc", Do: "close"}}
}
