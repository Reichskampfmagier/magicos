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
	for _, want := range []string{"первая", "вторая", "n.md", "normal", "1:1"} {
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

	lv.typ(txt("A")...)
	lv.pump("A — вставка", func(m model) bool { return m.scr.mode == "insert" })
	if c := lv.m.cursor(); c == nil || c.Shape != tea.CursorBar {
		t.Errorf("курсор во вставке: %+v", c)
	}
	lv.typ(txt(" ок")...)
	// Столбец — в знаках, не в байтах: «вторая ок» — 9 знаков, курсор за ними.
	lv.pump("набранный текст", func(m model) bool { return screenHas("вторая ок")(m) && m.pos == [2]int{2, 10} })
	if !strings.Contains(ansi.Strip(lv.m.render()), "insert") {
		t.Error("в нижней линии не insert")
	}

	lv.typ(tea.KeyPressMsg{Code: tea.KeyEscape})
	lv.pump("Esc — normal", func(m model) bool { return m.scr.mode == "normal" })

	// Окно уже — сетка Neovim тоже.
	lv.update(tea.WindowSizeMsg{Width: 60, Height: 10})
	l = lv.m.layout()
	lv.pump("новый размер сетки", func(m model) bool { return m.scr.w == l.editW && m.scr.h == l.h })

	// Фокус в дереве — буквы в Neovim не уходят.
	lv.typ(tea.KeyPressMsg{Code: tea.KeyLeft, Mod: tea.ModAlt})
	lv.typ(txt("dd")...)
	lv.typ(tea.KeyPressMsg{Code: tea.KeyRight, Mod: tea.ModAlt})
	lv.typ(txt("x")...) // x в редакторе — удалить знак под курсором («к» в конце)
	lv.pump("x удалил знак", screenHas("вторая о"))
	if !screenHas("первая")(lv.m) {
		t.Error("dd в дереве дошло до Neovim")
	}
}
