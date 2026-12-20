package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// live — окно с настоящим Neovim: сообщения Neovim идут в канал, pump
// отдаёт их модели.
type live struct {
	t    *testing.T
	m    model
	msgs chan tea.Msg
}

// newLive — окно w×h с Neovim на заметке text. Без nvim — тест пропускается.
// Всё, что Neovim мог бы записать (XDG_*), — во временные папки.
func newLive(t *testing.T, text string, w, h int) *live {
	t.Helper()
	if _, err := exec.LookPath("nvim"); err != nil {
		t.Skip("nvim не установлен")
	}
	tmp := t.TempDir()
	for _, k := range []string{"XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_STATE_HOME", "XDG_CACHE_HOME"} {
		t.Setenv(k, filepath.Join(tmp, k))
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "n.md"), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	lv := &live{t: t, msgs: make(chan tea.Msg, 4096)}
	e := newEditor()
	e.send = func(msg tea.Msg) { lv.msgs <- msg }
	t.Cleanup(e.stop)
	lv.m = sized(settings{}, w, h)
	lv.m.ed, lv.m.dir, lv.m.file = e, dir, "n.md"
	l := lv.m.layout()
	lv.update(e.start(dir, "n.md", l.editW, l.h)())
	return lv
}

func (lv *live) update(msg tea.Msg) {
	mm, _ := lv.m.Update(msg)
	lv.m = mm.(model)
}

// pump — отдавать модели сообщения Neovim, пока не выполнится ok (не
// дольше 3 секунд).
func (lv *live) pump(what string, ok func(m model) bool) {
	lv.t.Helper()
	deadline := time.After(3 * time.Second)
	for !ok(lv.m) {
		select {
		case msg := <-lv.msgs:
			lv.update(msg)
		case <-deadline:
			lv.t.Fatalf("не дождались: %s\nэкран:\n%s\nошибка: %s", what, ansi.Strip(lv.m.render()), lv.m.err)
		}
	}
}

// settle — отдавать модели сообщения Neovim десятую долю секунды.
func (lv *live) settle() {
	end := time.After(100 * time.Millisecond)
	for {
		select {
		case msg := <-lv.msgs:
			lv.update(msg)
		case <-end:
			return
		}
	}
}

func (lv *live) typ(keys ...tea.KeyPressMsg) {
	for _, k := range keys {
		lv.update(k)
	}
}

func txt(s string) []tea.KeyPressMsg {
	var out []tea.KeyPressMsg
	for _, r := range s {
		out = append(out, tea.KeyPressMsg{Code: r, Text: string(r)})
	}
	return out
}

func screenHas(s string) func(model) bool {
	return func(m model) bool { return m.scr != nil && strings.Contains(m.scr.text(), s) }
}

func TestNvimLive(t *testing.T) {
	lv := newLive(t, "первая\nвторая\n", 80, 12)
	lv.pump("текст и курсор", func(m model) bool {
		return screenHas("первая")(m) && m.pos == [2]int{1, 1} && m.scr.mode == "normal"
	})
	frame := ansi.Strip(lv.m.render())
	for _, want := range []string{"первая", "вторая", "n.md", "read", "1:1"} {
		if !strings.Contains(frame, want) {
			t.Errorf("в кадре нет %q:\n%s", want, frame)
		}
	}
	l := lv.m.layout()
	if c := lv.m.cursor(); c == nil || c.Shape != tea.CursorBlock || c.X != l.editX || c.Y != 1 {
		t.Errorf("курсор в normal: %+v", c)
	}

	lv.typ(txt("j")...)
	lv.pump("j — вторая строка", func(m model) bool { return m.pos == [2]int{2, 1} })

	// read: файл не меняется — ни вставкой, ни командами.
	lv.typ(txt("ix")...)
	lv.pump("правка отклонена", func(m model) bool { return frameHas("E21")(m) && m.scr.mode == "normal" })
	if !screenHas("вторая")(lv.m) || screenHas("xвторая")(lv.m) {
		t.Error("в read файл изменился")
	}

	// Ctrl+I — write: сразу вставка, курсор — черта.
	lv.typ(ctrlI)
	lv.pump("write — вставка", func(m model) bool { return m.scr.mode == "insert" && bottomHas("write")(m) })
	if c := lv.m.cursor(); c == nil || c.Shape != tea.CursorBar {
		t.Errorf("курсор во вставке: %+v", c)
	}
	lv.typ(txt("ок ")...)
	// Столбец — в знаках, не в байтах: «ок » — 3 знака, курсор за ними.
	lv.pump("набранный текст", func(m model) bool { return screenHas("ок вторая")(m) && m.pos == [2]int{2, 4} })

	// Esc не выходит из вставки, Ctrl+C выходит в Neovim — сторож
	// возвращает вставку туда же: текст продолжается с того же места.
	lv.typ(tea.KeyPressMsg{Code: tea.KeyEscape})
	lv.typ(txt("а")...)
	lv.pump("после Esc — вставка", screenHas("ок авторая"))
	lv.typ(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
	lv.settle() // Ctrl+C в Neovim сбрасывает ещё не прочитанный ввод
	lv.typ(txt("б")...)
	lv.pump("после Ctrl+C — вставка на месте", func(m model) bool { return screenHas("ок абвторая")(m) && m.scr.mode == "insert" })
	// И в конце строки — тоже (там Esc сдвигает курсор сильнее всего).
	lv.typ(tea.KeyPressMsg{Code: tea.KeyEnd})
	lv.typ(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
	lv.settle()
	lv.typ(txt("!")...)
	lv.pump("конец строки", screenHas("ок абвторая!"))
	// Команда через Ctrl+O — и снова вставка.
	lv.typ(tea.KeyPressMsg{Code: 'o', Mod: tea.ModCtrl})
	lv.typ(txt(":echo 1")...)
	lv.typ(tea.KeyPressMsg{Code: tea.KeyEnter})
	lv.pump("после команды — вставка", func(m model) bool { return m.scr.mode == "insert" && len(m.scr.cmd) == 0 })

	// Ctrl+I — обратно read: обычный режим, правки снова нельзя.
	lv.typ(ctrlI)
	lv.pump("read — normal", func(m model) bool { return m.scr.mode == "normal" && bottomHas("read")(m) })
	lv.typ(txt("dd")...)
	lv.pump("dd отклонён", frameHas("E21"))
	if !screenHas("ок абвторая!")(lv.m) {
		t.Error("dd в read удалил строку")
	}

	// Окно уже — сетка Neovim тоже.
	lv.update(tea.WindowSizeMsg{Width: 60, Height: 10})
	l = lv.m.layout()
	lv.pump("новый размер сетки", func(m model) bool { return m.scr.w == l.editW && m.scr.h == l.h })

	// Фокус в дереве — клавиши в Neovim не уходят: k не двигает курсор.
	lv.typ(tea.KeyPressMsg{Code: tea.KeyLeft, Mod: tea.ModAlt})
	lv.typ(txt("k")...)
	lv.settle()
	if lv.m.pos[0] != 2 {
		t.Error("k в дереве дошло до Neovim")
	}
	lv.typ(tea.KeyPressMsg{Code: tea.KeyRight, Mod: tea.ModAlt})
	lv.typ(txt("k")...)
	lv.pump("k в редакторе", func(m model) bool { return m.pos[0] == 1 })
}

var ctrlI = tea.KeyPressMsg{Code: 'i', Mod: tea.ModCtrl}

// frameHas — в кадре (обычным текстом) есть s.
func frameHas(s string) func(model) bool {
	return func(m model) bool { return strings.Contains(ansi.Strip(m.render()), s) }
}

// bottomHas — в нижней линии рамки есть s.
func bottomHas(s string) func(model) bool {
	return func(m model) bool {
		lines := strings.Split(ansi.Strip(m.render()), "\n")
		return len(lines) >= 2 && strings.Contains(lines[len(lines)-2], s)
	}
}

func TestNvimCmdline(t *testing.T) {
	lv := newLive(t, "alpha\nalphabet\nalpine\n", 130, 16) // ошибка влезает в нижнюю линию
	lv.pump("текст", screenHas("alphabet"))
	enter := tea.KeyPressMsg{Code: tea.KeyEnter}
	esc := tea.KeyPressMsg{Code: tea.KeyEscape}
	tab := tea.KeyPressMsg{Code: tea.KeyTab}

	// Командная строка — в нижней линии, курсор — в ней.
	lv.typ(txt(":nosuch")...)
	lv.pump("командная строка", bottomHas(":nosuch"))
	if c := lv.m.cursor(); c == nil || c.Y != lv.m.layout().h+1 {
		t.Errorf("курсор не в командной строке: %+v", c)
	}
	// Ошибка — там же, словом и глифом; следующая клавиша её убирает.
	lv.typ(enter)
	lv.pump("ошибка", bottomHas("! E492"))
	lv.typ(txt("j")...)
	lv.pump("ошибка ушла", func(m model) bool { return !bottomHas("E492")(m) && m.pos[0] == 2 })

	// Дополнение команды — меню над нижней линией.
	lv.typ(txt(":echo")...) // echo, echoerr, echohl…
	lv.typ(tab)
	lv.pump("меню дополнения", func(m model) bool { return m.scr.pum != nil && frameHas("│ echoerr")(m) })
	lv.typ(esc)
	lv.pump("меню закрылось", func(m model) bool { return m.scr.pum == nil && len(m.scr.cmd) == 0 })

	// Многострочное сообщение — окошком.
	lv.typ(txt(`:echo "one\ntwo"`)...)
	lv.typ(enter)
	lv.pump("окошко сообщения", func(m model) bool { return frameHas("│ one")(m) && frameHas("│ two")(m) })

	// Дополнение при вводе — меню под словом.
	lv.typ(txt("G")...)
	lv.typ(ctrlI) // write
	lv.typ(tea.KeyPressMsg{Code: tea.KeyEnd}, tea.KeyPressMsg{Code: tea.KeyEnter})
	lv.typ(txt("al")...)
	lv.typ(tea.KeyPressMsg{Code: 'n', Mod: tea.ModCtrl})
	lv.pump("меню слов", func(m model) bool { return m.scr.pum != nil && frameHas("│ alphabet")(m) })
	if frameHas("│ one")(lv.m) {
		t.Error("старое сообщение не ушло")
	}
	// Esc в write закрывает меню, а вставка остаётся.
	lv.typ(esc)
	lv.pump("меню закрылось, вставка", func(m model) bool { return m.scr.mode == "insert" && m.scr.pum == nil })
	if !m(lv).set.Write {
		t.Error("режим сбился")
	}
}

func m(lv *live) model { return lv.m }

// Команды в русской раскладке — с живым Neovim (read: обычный режим).
func TestNvimRussian(t *testing.T) {
	lv := newLive(t, "один два\nтри\n", 80, 12)
	lv.pump("текст", screenHas("один два"))
	ru := func(typed, base rune) tea.KeyPressMsg {
		return tea.KeyPressMsg{Code: typed, Text: string(typed), BaseCode: base}
	}

	lv.typ(ru('о', 'j')) // j
	lv.pump("о — вниз", func(m model) bool { return m.pos == [2]int{2, 1} })
	lv.typ(ru('л', 'k'), ru('а', 'f'), ru('в', 'd'))                           // k, затем f и русская «в»
	lv.pump("fв — к «в»", func(m model) bool { return m.pos == [2]int{1, 7} }) // «один дв»: «в» — седьмой знак
	// «.» на клавише / — поиск; в строке поиска — русский текст как набран.
	lv.typ(ru('.', '/'), ru('т', 'n'), ru('р', 'h'))
	lv.pump("строка поиска", bottomHas("/тр"))
	lv.typ(tea.KeyPressMsg{Code: tea.KeyEnter})
	lv.pump("нашлось «тр»", func(m model) bool { return m.pos == [2]int{2, 1} })
	// Ж (Shift+;) — командная строка.
	lv.typ(tea.KeyPressMsg{Code: 'ж', Text: "Ж", BaseCode: ';', Mod: tea.ModShift})
	lv.pump("Ж — командная строка", func(m model) bool { _, ok := m.scr.cmdActive(); return ok && bottomHas("─ : ")(m) })
}
