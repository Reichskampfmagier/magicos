package main

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
)

// memClip — буфер обмена в памяти вместо wl-copy и wl-paste.
type memClip struct {
	mu   sync.Mutex
	text string
}

func (c *memClip) get() string { c.mu.Lock(); defer c.mu.Unlock(); return c.text }
func (c *memClip) set(s string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.text = s
}

func fakeClip(t *testing.T) *memClip {
	t.Helper()
	c := &memClip{}
	cp, ps := clipCopy, clipPaste
	clipCopy = func(s string) error { c.set(s); return nil }
	clipPaste = func() (string, error) { return c.get(), nil }
	t.Cleanup(func() { clipCopy, clipPaste = cp, ps })
	return c
}

// keyed — клавиша по имени: «shift+right», «ctrl+z», «ctrl+shift+left»…
func keyed(name string) tea.KeyPressMsg {
	codes := map[string]rune{"left": tea.KeyLeft, "right": tea.KeyRight, "up": tea.KeyUp, "down": tea.KeyDown,
		"home": tea.KeyHome, "end": tea.KeyEnd, "enter": tea.KeyEnter, "backspace": tea.KeyBackspace,
		"delete": tea.KeyDelete, "esc": tea.KeyEscape}
	var k tea.KeyPressMsg
	for _, p := range strings.Split(name, "+") {
		switch p {
		case "ctrl":
			k.Mod |= tea.ModCtrl
		case "shift":
			k.Mod |= tea.ModShift
		case "alt":
			k.Mod |= tea.ModAlt
		default:
			k.Code = codes[p]
			if k.Code == 0 {
				k.Code = []rune(p)[0]
			}
		}
	}
	return k
}

// press — клавиши через пробел; «'текст» — набрать текст, «_» в нём —
// пробел.
func (lv *live) press(keys string) {
	for _, k := range strings.Fields(keys) {
		if s, ok := strings.CutPrefix(k, "'"); ok {
			lv.typ(txt(strings.ReplaceAll(s, "_", " "))...)
		} else {
			lv.typ(keyed(k))
		}
		lv.wait(12 * time.Millisecond) // не быстрее руки: Neovim успевает сказать режим
	}
}

// buf — текст буфера: Neovim уже разобрал всё, что ему послали.
func (lv *live) buf() string {
	lv.t.Helper()
	lv.wait(40 * time.Millisecond)
	return fmt.Sprint(lv.luaResult("return table.concat(vim.api.nvim_buf_get_lines(0, 0, -1, true), '\\n')"))
}

// write — включить write и дождаться вставки.
func (lv *live) write() {
	lv.t.Helper()
	lv.typ(ctrlI)
	lv.pump("write", func(m model) bool { return m.scr != nil && m.scr.mode == "insert" })
	lv.settle()
}

func TestNvimTextKeys(t *testing.T) {
	clip := fakeClip(t)
	for _, c := range []struct{ name, text, keys, want, clip string }{
		{"набранное заменяет выделенное", "один два", "shift+right shift+right 'Я", "Яин два", ""},
		{"до конца строки", "один\nдва", "shift+end 'Я", "Я\nдва", ""},
		{"с конца строки влево", "один", "end shift+left shift+left 'Я", "одЯ", ""},
		{"от конца до начала", "один\nдва", "end shift+home 'Я", "Я\nдва", ""},
		{"через край строки", "один\nдва", "end shift+right 'Я", "одинЯдва", ""},
		{"вниз", "один\nдва", "right shift+down 'Я", "оЯва", ""},
		{"вверх", "один\nдва", "down right shift+up 'Я", "оЯва", ""},
		{"по слову", "один, два три", "ctrl+shift+right 'Я", "Я, два три", ""},
		{"два слова назад", "один два три", "end ctrl+shift+left ctrl+shift+left 'Я", "один Я", ""},
		{"слово без выделения", "один два", "ctrl+right 'Я", "одинЯ два", ""},
		{"слово из одной буквы", "я и ты", "ctrl+right ctrl+right 'Я", "я иЯ ты", ""},
		{"влево — к началу выделения", "один два", "right shift+right shift+right left 'Я", "оЯдин два", ""},
		{"вправо — к концу", "один два", "right shift+right shift+right right 'Я", "одиЯн два", ""},
		{"обратное выделение, вправо", "один два", "end shift+left shift+left right 'Я", "один дваЯ", ""},
		{"backspace стирает выделенное", "один два", "shift+right shift+right backspace 'Я", "Яин два", ""},
		{"delete", "один два", "shift+right delete", "дин два", ""},
		{"esc снимает", "один", "right shift+right esc 'Я", "одЯин", ""},
		{"копировать", "один два", "shift+right shift+right ctrl+c", "один два", "од"},
		{"копировать до конца строки", "один\nдва", "end shift+left ctrl+c", "один\nдва", "н"},
		{"копировать, вставить", "один", "shift+right ctrl+c right ctrl+v 'Я", "ооЯдин", "о"},
		{"вырезать, вставить в конец", "один два", "ctrl+shift+right ctrl+x end ctrl+v 'Я", " дваодинЯ", "один"},
		{"вставить поверх", "один два", "ctrl+shift+right ctrl+c end ctrl+shift+left ctrl+v 'Я", "один одинЯ", "один"},
		{"выделить всё", "один\nдва\nтри", "down ctrl+a ctrl+c 'Я", "Я", "один\nдва\nтри"},
		{"без выделения копировать нечего", "один", "ctrl+c 'Я", "Яодин", ""},
		{"отмена по словам", "", "'раз_два_три ctrl+z", "раз два ", ""},
		{"отмена дважды и возврат", "", "'раз_два_три ctrl+z ctrl+z ctrl+shift+z 'Я", "раз два Я", ""},
		{"отмена вставки", "", "'раз ctrl+a ctrl+c end ctrl+v ctrl+z 'Я", "разЯ", "раз"},
		{"отмена вырезания", "один два", "ctrl+shift+right ctrl+x ctrl+z", "один два", "один"},
		{"отмена замены", "один два", "ctrl+shift+right 'Я ctrl+z", "один два", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			clip.set("")
			lv := newLive(t, c.text+"\n", 80, 12)
			lv.pump("текст", func(m model) bool { return m.scr != nil && m.scr.mode == "normal" && m.pos[0] > 0 })
			lv.write()
			lv.press(c.keys)
			if got := lv.buf(); got != c.want {
				t.Errorf("%s: %q, want %q", c.keys, got, c.want)
			}
			if got := clip.get(); got != c.clip {
				t.Errorf("%s: в буфере %q, want %q", c.keys, got, c.clip)
			}
			if lv.m.err != "" {
				t.Errorf("ошибка %q", lv.m.err)
			}
		})
	}
}

// Перенесённый абзац: стрелки, Home и End идут по строкам на экране.
func TestNvimWrappedMoves(t *testing.T) {
	word := "слово "
	lv := newLive(t, strings.Repeat(word, 20)+"\nконец\n", 140, 12) // колонка 82 — по 13 слов
	lv.pump("текст", screenHas("конец"))
	lv.write()
	for _, c := range []struct {
		keys string
		want [2]int
	}{
		{"down", [2]int{1, 79}},
		{"end", [2]int{1, 121}},
		{"home", [2]int{1, 79}},
		{"up", [2]int{1, 1}},
		{"down down", [2]int{2, 1}},
		{"down", [2]int{2, 6}}, // ниже некуда — к концу
	} {
		lv.press(c.keys)
		lv.pump(c.keys, func(m model) bool { return m.pos == c.want })
	}
}

// read: выделить и скопировать можно, править — нет.
func TestNvimTextKeysRead(t *testing.T) {
	clip := fakeClip(t)
	clip.set("буфер")
	lv := newLive(t, "один два\n", 80, 12)
	lv.pump("текст", screenHas("один"))
	lv.settle()
	lv.press("ctrl+v ctrl+x ctrl+z")
	if got := lv.buf(); got != "один два" || lv.m.err != "" || lv.m.scr.mode != "normal" {
		t.Errorf("read: %q, режим %s, ошибка %q", got, lv.m.scr.mode, lv.m.err)
	}
	lv.press("shift+right ctrl+c")
	lv.pump("скопировано", func(model) bool { return clip.get() == "од" }) // знак под курсором — тоже
	lv.press("right")
	lv.pump("выделение снято", func(m model) bool { return m.scr.mode == "normal" })
	lv.press("ctrl+a ctrl+c")
	lv.pump("всё", func(model) bool { return strings.HasPrefix(clip.get(), "один два") })
}

// Фокус на дереве — сочетания остаются у файлов, в редакторе — у текста.
func TestTextKeysFocus(t *testing.T) {
	base := t.TempDir()
	if err := os.WriteFile(filepath.Join(base, "n.md"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	m := treeModel(t, base)
	m.file, m.ed = "n.md", newEditor()
	if mm, _ := m.key(ctrlA); !mm.tree.create {
		t.Error("ctrl+a в дереве не открывает меню создания")
	}
	m.focus = focusEditor
	if mm, _ := m.key(ctrlA); mm.tree.create || mm.focus != focusEditor {
		t.Error("ctrl+a в редакторе ушло дереву")
	}
	m.file = "" // без файла править нечего — дереву, как раньше
	if mm, _ := m.key(ctrlA); !mm.tree.create {
		t.Error("ctrl+a без файла не открывает меню создания")
	}
}

// Текст заметок не попадает в историю буфера и в аргументы команд.
func TestCopyArgs(t *testing.T) {
	if !slices.Contains(copyArgs, "--sensitive") {
		t.Error("буфер не помечен sensitive")
	}
}

// Вставка из терминала — туда же, строки в любом виде.
func TestNvimTerminalPaste(t *testing.T) {
	lv := newLive(t, "один\n", 80, 12)
	lv.pump("текст", screenHas("один"))
	lv.update(tea.PasteMsg{Content: "нет"})
	if got := lv.buf(); got != "один" {
		t.Errorf("read: %q", got)
	}
	lv.write()
	lv.update(tea.PasteMsg{Content: "а\r\nб"})
	lv.press("'Я")
	if got := lv.buf(); got != "а\nбЯодин" {
		t.Errorf("write: %q", got)
	}
}
