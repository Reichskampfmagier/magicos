package main

import (
	"fmt"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// row — строка n экрана Neovim без пробелов справа.
func (lv *live) row(n int) string {
	if lv.m.scr == nil { // первый кадр ещё не пришёл
		return ""
	}
	lines := strings.Split(lv.m.scr.text(), "\n")
	return strings.TrimRight(lines[n], " ")
}

// shows — дождаться строки n экрана want.
func (lv *live) shows(n int, want string) {
	lv.t.Helper()
	end := time.Now().Add(time.Second)
	for lv.row(n) != want {
		if time.Now().After(end) {
			lv.t.Errorf("строка %d: %q, want %q", n, lv.row(n), want)
			return
		}
		lv.wait(10 * time.Millisecond)
	}
}

const marked = "# Заголовок\n\nобычный **жирный** и *курсив* конец\n~~нет~~ ==маркер== `код` ***оба*** [имя](адрес)\n\n```\n**код** # нет\n```\n- пункт **с жирным**\n"

// read: знаков форматирования не видно нигде, остальное — как было.
func TestNvimMarksHiddenRead(t *testing.T) {
	lv := newLive(t, marked, 140, 16)
	lv.pump("текст", screenHas("Заголовок"))
	lv.shows(0, "Заголовок")
	lv.shows(2, "обычный жирный и курсив конец")
	lv.shows(3, "нет маркер код оба [имя](адрес)")
	lv.shows(5, "```")
	lv.shows(6, "**код** # нет")
	lv.shows(8, "- пункт с жирным")
	// Курсор не застревает на скрытом: каждое нажатие — на соседний знак.
	lv.press("down down")
	lv.pump("третья строка", func(m model) bool { return m.pos[0] == 3 })
	for i := 1; i <= len([]rune("обычный жирный и курсив конец"))-1; i++ {
		lv.press("right")
		lv.wait(10 * time.Millisecond)
		if lv.m.scr.col != i {
			t.Fatalf("вправо ×%d: курсор в столбце %d", i, lv.m.scr.col)
		}
	}
	for i := len([]rune("обычный жирный и курсив конец")) - 2; i >= 0; i-- {
		lv.press("left")
		lv.wait(10 * time.Millisecond)
		if lv.m.scr.col != i {
			t.Fatalf("влево до %d: курсор в столбце %d", i, lv.m.scr.col)
		}
	}
}

// write: видны знаки только у элемента с курсором или задетого выделением;
// # — у строки с курсором.
func TestNvimMarksShown(t *testing.T) {
	lv := newLive(t, marked, 140, 16)
	lv.pump("текст", screenHas("Заголовок"))
	lv.write()
	const plain = "обычный жирный и курсив конец"
	lv.shows(0, "# Заголовок")
	lv.shows(2, plain)
	lv.press("down down")
	lv.shows(0, "Заголовок")
	lv.shows(2, plain)
	lv.press("ctrl+right right") // вплотную перед **
	lv.shows(2, "обычный **жирный** и курсив конец")
	lv.press("ctrl+right ctrl+right ctrl+right right right") // **, слово, **, пробел
	lv.shows(2, plain)
	lv.press("end")
	lv.shows(2, plain)
	lv.press("ctrl+shift+left ctrl+shift+left") // выделение задело курсив
	lv.shows(2, "обычный жирный и *курсив* конец")
	lv.press("shift+home")
	lv.shows(2, "обычный **жирный** и *курсив* конец")
	lv.press("ctrl+i") // read — снова всё спрятано
	lv.shows(2, plain)
}

// Файл длиннее экрана: прокрутили — знаки спрятаны и там; вставили выше —
// метки на своих местах.
func TestNvimMarksLong(t *testing.T) {
	var b strings.Builder
	for i := 1; i <= 600; i++ {
		fmt.Fprintf(&b, "## Раздел %d\nтекст **жирный** %d\n", i, i)
	}
	lv := newLive(t, b.String(), 140, 16)
	lv.pump("текст", screenHas("Раздел 1"))
	lv.typ(txt("G")...)
	lv.pump("конец", screenHas("Раздел 600"))
	lv.settle()
	if s := lv.m.scr.text(); strings.Contains(s, "**") || strings.Contains(s, "##") {
		t.Errorf("знаки видны после прокрутки:\n%s", s)
	}
	lv.typ(txt("gg")...)
	lv.pump("начало", screenHas("Раздел 1"))
	lv.write()
	lv.press("'* enter '**новый**_ enter")
	lv.settle()
	lv.shows(1, "новый")
	lv.shows(3, "текст жирный 1")
}

// Ctrl+B, Alt+↑↓ и типы меню: было → стало. format:x — тип из меню.
func TestNvimFormat(t *testing.T) {
	for _, c := range []struct{ name, text, keys, want string }{
		{"слово под курсором", "один два", "right ctrl+b", "**один** два"},
		{"курсив", "один два", "right ctrl+b ctrl+b", "*один* два"},
		{"круг", "один два", "right ctrl+b ctrl+b ctrl+b", "один два"},
		{"печатать дальше", "один два", "right ctrl+b 'я", "**оядин** два"},
		{"выделение", "один два три", "ctrl+shift+right ctrl+shift+right ctrl+b", "**один два** три"},
		{"выделение остаётся", "один два", "ctrl+shift+right ctrl+b 'я", "**я** два"},
		{"часть слова", "один", "right shift+right shift+right ctrl+b", "о**ди**н"},
		{"пробелы по краям", "один два три", "ctrl+right shift+right ctrl+shift+right shift+right ctrl+b", "один **два** три"},
		{"смешанное — сначала жирное", "**один** два", "ctrl+a ctrl+b", "**один два**"},
		{"снять с части", "**один два три**", "ctrl+right ctrl+right right right format:b", "**один** два **три**"},
		{"соседние сливаются", "**один** два", "end ctrl+shift+left shift+left ctrl+b", "**один два**"},
		{"вложенный курсив", "**один два**", "end left left ctrl+shift+left format:i", "**один *два***"},
		{"зачёркнутый и жирный", "один", "format:s ctrl+b", "**~~один~~**"},
		{"зачёркнутый снять", "~~один~~", "right format:s", "один"},
		{"маркер", "один два", "format:h", "==один== два"},
		{"маркер снять", "==один== два", "right right right format:h", "один два"},
		{"код", "один два", "format:c", "`один` два"},
		{"код с ` внутри", "а`б", "ctrl+a format:c", "``а`б``"},
		{"часть кода — весь код", "`один два`", "right right format:b", "**`один два`**"},
		{"курсор на знаках", "**один два**", "ctrl+b ctrl+b", "один два"},
		{"сброс", "**а *б*** ~~в~~ ==г== `д` е", "ctrl+a format:clear", "а б в г д е"},
		{"сброс одного слова", "**один** *два*", "right right right format:clear", "один *два*"},
		{"список", "- один\n- два", "ctrl+a ctrl+b", "- **один**\n- **два**"},
		{"цитата", "> один", "ctrl+a ctrl+b", "> **один**"},
		{"заголовок и текст", "## один\n\nдва", "ctrl+a ctrl+b", "## **один**\n\n**два**"},
		{"абзац из двух строк", "один\nдва", "ctrl+a ctrl+b", "**один**\n**два**"},
		{"элемент на две строки", "**один\nдва**", "right right right format:b", "один\n**два**"},
		{"блок кода", "```\nодин\n```", "down ctrl+b", "```\nодин\n```"},
		{"латиница и знаки", "a, b.", "ctrl+a ctrl+b", "**a, b.**"},
		{"подпись ссылки", "[имя](адрес)", "right right ctrl+b", "[**имя**](адрес)"},
		{"не слово", "один  два", "ctrl+right right ctrl+b", "один  два"},
		{"отмена — один шаг", "один", "ctrl+b ctrl+z", "один"},
		{"отмена двух", "один", "ctrl+b ctrl+b ctrl+z", "**один**"},

		{"заголовок", "один", "alt+up", "###### один"},
		{"крупнее", "один", "alt+up alt+up", "##### один"},
		{"до края", "## один", "alt+up alt+up alt+up", "# один"},
		{"мельче", "# один", "alt+down", "## один"},
		{"обычный", "###### один", "alt+down alt+down", "один"},
		{"курсор на месте", "один", "right right alt+up 'я", "###### одяин"},
		{"пустая строка", "", "alt+up 'я", "###### я"},
		{"несколько строк", "один\n\n# два", "ctrl+a alt+down", "один\n\n## два"},
		{"несколько строк крупнее", "один\n\n### два", "ctrl+a alt+up", "###### один\n\n## два"},
		{"в списке", "- один", "alt+up", "- ###### один"},
		{"в коде", "```\nодин\n```", "down alt+up", "```\nодин\n```"},
		{"отмена заголовка", "один", "alt+up alt+up ctrl+z", "###### один"},
	} {
		t.Run(c.name, func(t *testing.T) {
			fakeClip(t)
			lv := newLive(t, c.text+"\n", 120, 12)
			lv.pump("текст", func(m model) bool { return m.scr != nil && m.scr.mode == "normal" && m.pos[0] > 0 })
			lv.write()
			for _, k := range strings.Fields(c.keys) {
				if ty, ok := strings.CutPrefix(k, "format:"); ok {
					lv.m.ed.lua("lagezentrum_format(...)", ty)
					lv.wait(12 * time.Millisecond)
					continue
				}
				lv.press(k)
			}
			if got := lv.buf(); got != c.want {
				t.Errorf("%q, want %q\n%s", got, c.want, ansi.Strip(lv.m.render()))
			}
			if lv.m.err != "" || lv.m.scr.mode != "insert" && !strings.HasPrefix(lv.m.scr.mode, "visual") {
				t.Errorf("режим %q, ошибка %q", lv.m.scr.mode, lv.m.err)
			}
		})
	}
}

// Меню Ctrl+Shift+B: состояние видно глифами, после выбора не закрывается,
// выделение цело; буквы — в любой раскладке.
func TestNvimFormatMenu(t *testing.T) {
	lv := newLive(t, "**один** два\n", 120, 16)
	lv.pump("текст", screenHas("два"))
	lv.press("ctrl+shift+b")
	if lv.m.format.open {
		t.Fatal("меню открылось в read")
	}
	lv.write()
	lv.press("ctrl+right ctrl+shift+right ctrl+shift+b")
	lv.pump("жирный отмечен", frameHas("b ● bold"))
	if !frameHas("i ○ italic")(lv.m) || !frameHas("x clear")(lv.m) || lv.m.cursor() != nil {
		t.Errorf("меню:\n%s", ansi.Strip(lv.m.render()))
	}
	for i, r := range strings.Split(ansi.Strip(lv.m.render()), "\n")[:15] {
		if w := ansi.StringWidth(r); w != 120 {
			t.Errorf("строка %d шириной %d", i, w)
		}
	}
	lv.typ(tea.KeyPressMsg{Code: 'ы', BaseCode: 's', Text: "ы"})
	lv.pump("зачёркнутый", frameHas("s ● strike"))
	lv.press("x")
	lv.pump("сброшено", func(m model) bool { return frameHas("s ○ strike")(m) && frameHas("b ○ bold")(m) })
	if got := lv.buf(); got != "один два" || !lv.m.format.open {
		t.Errorf("%q, меню открыто: %v", got, lv.m.format.open)
	}
	lv.press("up enter") // clear был выбран: выше — code
	lv.pump("код", frameHas("c ● code"))
	lv.press("esc 'я")
	if got := lv.buf(); got != "`я` два" || lv.m.format.open {
		t.Errorf("после меню: %q", got)
	}
}
