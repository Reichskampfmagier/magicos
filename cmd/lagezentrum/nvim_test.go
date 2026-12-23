package main

import (
	"fmt"
	"github.com/neovim/go-client/nvim"
	"image/color"
	"magicos/internal/theme"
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
	// Свой HOME: модель сохраняет настройки (Ctrl+I и т. п.), и они не
	// должны попасть в настоящие ~/.config/magicos.
	t.Setenv("HOME", filepath.Join(tmp, "home"))
	for _, k := range []string{"XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_STATE_HOME", "XDG_CACHE_HOME", "XDG_RUNTIME_DIR"} {
		t.Setenv(k, filepath.Join(tmp, k))
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "n.md"), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	lv := &live{t: t, msgs: make(chan tea.Msg, 4096)}
	e := newEditor()
	e.send = func(msg tea.Msg) { lv.msgs <- msg }
	t.Cleanup(func() { // после перезапуска — уже другой
		if lv.m.ed != nil {
			lv.m.ed.stop()
		}
	})
	lv.m = sized(settings{}, w, h)
	lv.m.ed, lv.m.base, lv.m.file, lv.m.cwd = e, dir, "n.md", t.TempDir()
	lv.m.out = &sender{send: e.send}
	l := lv.m.layout()
	lv.update(e.start(lv.m.cwd, dir, filepath.Join(dir, "n.md"), l.textW, l.h)())
	return lv
}

func (lv *live) update(msg tea.Msg) {
	mm, cmd := lv.m.Update(msg)
	lv.m = mm.(model)
	lv.run(cmd)
}

// run — выполнить команду модели в фоне, ответ — в очередь сообщений
// (так запускается Neovim заново после выхода).
func (lv *live) run(cmd tea.Cmd) {
	if cmd == nil {
		return
	}
	go func() {
		msg := cmd()
		if b, ok := msg.(tea.BatchMsg); ok {
			for _, c := range b {
				lv.run(c)
			}
			return
		}
		if msg != nil {
			lv.msgs <- msg
		}
	}()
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
func (lv *live) settle() { lv.wait(100 * time.Millisecond) }

// wait — отдавать модели сообщения Neovim d.
func (lv *live) wait(d time.Duration) {
	end := time.After(d)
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
	if c := lv.m.cursor(); c == nil || c.Shape != tea.CursorBlock || c.X != l.textX || c.Y != 1 {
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
	lv.pump("новый размер сетки", func(m model) bool { return m.scr.w == l.textW && m.scr.h == l.h })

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

// Мышь в тексте — у Neovim: клик, выделение, колесо.
func TestNvimMouse(t *testing.T) {
	var text strings.Builder
	text.WriteString("первая строка\nвторая строка\n")
	for i := 3; i <= 60; i++ {
		fmt.Fprintf(&text, "строка %d\n", i)
	}
	lv := newLive(t, text.String(), 90, 14)
	lv.pump("текст", screenHas("вторая строка"))
	l := lv.m.layout()
	at := func(row, col int) tea.Mouse { return tea.Mouse{X: l.textX + col, Y: 1 + row, Button: tea.MouseLeft} }
	click := func(row, col int) {
		lv.update(tea.MouseClickMsg(at(row, col)))
		lv.update(tea.MouseReleaseMsg(at(row, col)))
	}

	// Клик ставит курсор: строка 2, знак 4 (столбец 3 — от нуля).
	click(1, 3)
	lv.pump("клик", func(m model) bool { return m.pos == [2]int{2, 4} })

	// Перетаскивание в read — обычное выделение.
	// Между событиями — паузы, как у руки: мышь не двигается быстрее
	// кадра терминала.
	lv.update(tea.MouseClickMsg(at(0, 0)))
	lv.wait(15 * time.Millisecond)
	lv.update(tea.MouseMotionMsg(at(0, 6)))
	lv.wait(15 * time.Millisecond)
	lv.update(tea.MouseReleaseMsg(at(0, 6)))
	lv.pump("выделение", func(m model) bool { return m.scr.mode == "visual" && bottomHas("visual")(m) })
	lv.typ(tea.KeyPressMsg{Code: tea.KeyEscape})
	lv.pump("normal", func(m model) bool { return m.scr.mode == "normal" })

	// Колесо прокручивает.
	wheel := at(3, 3)
	wheel.Button = tea.MouseWheelDown
	lv.update(tea.MouseWheelMsg(wheel))
	lv.pump("прокрутка", func(m model) bool { return !screenHas("первая строка")(m) })

	// Колесо над деревом текст не трогает.
	tree := tea.Mouse{X: 2, Y: 3, Button: tea.MouseWheelUp}
	lv.update(tea.MouseWheelMsg(tree))
	lv.settle()
	if screenHas("первая строка")(lv.m) {
		t.Error("колесо над деревом прокрутило текст")
	}

	// write: выделенное мышью заменяется набранным.
	lv.typ(tea.KeyPressMsg{Code: 'g'}, tea.KeyPressMsg{Code: 'g'})
	lv.typ(ctrlI)
	lv.pump("write", func(m model) bool { return m.scr.mode == "insert" && screenHas("первая строка")(m) })
	lv.update(tea.MouseClickMsg(at(0, 7)))
	lv.wait(15 * time.Millisecond)
	lv.update(tea.MouseMotionMsg(at(0, 12)))
	lv.wait(15 * time.Millisecond)
	lv.update(tea.MouseReleaseMsg(at(0, 12)))
	lv.pump("select", func(m model) bool { return m.scr.word() == "select" && bottomHas("select")(m) })
	lv.typ(txt("линия")...)
	lv.pump("замена", func(m model) bool { return screenHas("первая линия")(m) && m.scr.mode == "insert" })
}

// luaResult — выполнить Lua в живом Neovim и дождаться ответа.
func (lv *live) luaResult(code string, args ...any) any {
	lv.t.Helper()
	done := make(chan any, 1)
	lv.m.ed.request(func(v *nvim.Nvim) error {
		var r any
		err := v.ExecLua(code, &r, args...)
		done <- r
		return err
	})
	select {
	case r := <-done:
		return r
	case <-time.After(3 * time.Second):
		lv.t.Fatal("Neovim не ответил")
		return nil
	}
}

// rowText — строка row сетки Neovim обычным текстом.
func rowText(s *screen, row int) string {
	var b strings.Builder
	for _, c := range s.cells[row] {
		b.WriteString(c.text)
	}
	return b.String()
}

// cellAt — клетка сетки Neovim в строке row, где начинается s.
func cellAt(s *screen, row int, sub string) (cell, bool) {
	line := ""
	starts := []int{}
	for _, c := range s.cells[row] {
		starts = append(starts, len(line))
		line += c.text
	}
	i := strings.Index(line, sub)
	for col, st := range starts {
		if st == i {
			return s.cells[row][col], true
		}
	}
	return cell{}, false
}

// Метка на полях и подсветка — extmark: едут вместе с текстом.
func TestNvimMarks(t *testing.T) {
	lv := newLive(t, "первая\nвторая с подсветка внутри\nтретья\n", 90, 12)
	lv.pump("текст", screenHas("третья"))
	lv.m.ed.lua(highlightLua, hlGroups(lv.m.st)) // цвета, как при запуске (Init)
	if got := lv.luaResult("return lagezentrum_demo(...)", DemoWord, theme.GlyphActive); toInt(got) != 2 {
		t.Fatalf("метка не у второй строки: %v", got)
	}
	marked := func(row int) func(model) bool {
		return func(m model) bool {
			if row >= m.scr.h || !strings.HasPrefix(rowText(m.scr, row), theme.GlyphActive) {
				return false
			}
			c, ok := cellAt(m.scr, row, DemoWord)
			return ok && m.scr.attrs[c.hl].bg == hexInt(m.st.Tint[theme.Active])
		}
	}
	lv.pump("метка и подсветка на второй строке", marked(1))
	if strings.HasPrefix(rowText(lv.m.scr, 0), theme.GlyphActive) {
		t.Error("метка не только у своей строки")
	}

	// Выше вставили две строки — метка и подсветка уехали с текстом.
	lv.typ(ctrlI)
	lv.pump("write", func(m model) bool { return m.scr.mode == "insert" })
	lv.typ(tea.KeyPressMsg{Code: tea.KeyHome, Mod: tea.ModCtrl})
	lv.typ(tea.KeyPressMsg{Code: tea.KeyEnter}, tea.KeyPressMsg{Code: tea.KeyEnter})
	lv.pump("метка на четвёртой строке", marked(3))
	if rows, _ := lv.luaResult("return lagezentrum_marks()").([]any); len(rows) != 2 || toInt(rows[0]) != 4 {
		t.Errorf("extmark: %v", rows)
	}
}

// hexInt — цвет числом, как его присылает Neovim.
func hexInt(c color.Color) int {
	r, g, b, _ := c.RGBA()
	return int(r>>8)<<16 | int(g>>8)<<8 | int(b>>8)
}

// :q, :wq, ZZ закрывают файл, а не Neovim; без ! правки не теряются.
func TestNvimQuit(t *testing.T) {
	lv := newLive(t, "первая\nвторая\n", 90, 12)
	lv.pump("текст", screenHas("вторая"))
	enter := tea.KeyPressMsg{Code: tea.KeyEnter}
	ed := lv.m.ed

	// Правка, потом read: смена режима сохраняет — файл записан, и :q
	// закрывает его без E37; Neovim тот же.
	lv.typ(ctrlI)
	lv.typ(txt("новое ")...)
	lv.typ(ctrlI)
	lv.pump("правка", func(m model) bool { return screenHas("новое первая")(m) && m.scr.mode == "normal" })
	lv.pump("записано при смене режима", func(m model) bool {
		data, _ := os.ReadFile(filepath.Join(m.base, "n.md"))
		return strings.HasPrefix(string(data), "новое первая")
	})
	lv.typ(txt(":q")...)
	lv.typ(enter)
	lv.pump("закрыт", func(m model) bool { return m.file == "" && frameHas("no file")(m) })
	if lv.m.ed != ed || lv.m.nvimDown {
		t.Fatal("Neovim завершился")
	}
	// Без файла буквы никуда не идут, а «:» открывает командную строку.
	lv.typ(txt("dd")...)
	lv.settle()
	if lv.luaResult("return vim.fn.mode()") != "n" || lv.luaResult("return vim.bo.modified") != false {
		t.Error("буквы ушли в Neovim без файла")
	}
	lv.typ(txt(":")...)
	lv.pump("командная строка без файла", func(m model) bool { return m.scr.cmdLineOn() })
	lv.typ(esc)

}

// Neovim завершился (:qa! через сокращение не подменить — :quitall!
// целиком) — Lagezentrum запускает его заново с тем же файлом и режимом.
func TestNvimRestart(t *testing.T) {
	lv := newLive(t, "первая\nвторая\n", 90, 12)
	lv.pump("текст", screenHas("вторая"))
	lv.typ(ctrlI)
	lv.pump("write", func(m model) bool { return m.scr.mode == "insert" })
	old := lv.m.ed
	lv.m.ed.lua("vim.cmd('qall!')") // выход мимо своих команд
	lv.pump("новый Neovim", func(m model) bool { return m.ed != old && screenHas("вторая")(m) })
	lv.pump("снова write", func(m model) bool { return m.scr.mode == "insert" && bottomHas("n.md")(m) })
	if lv.m.nvimDown {
		t.Error("nvimDown после перезапуска")
	}

	// Падает раз за разом — больше не пробует.
	for i := 0; i < RestartMax; i++ {
		cur := lv.m.ed
		cur.lua("vim.cmd('qall!')")
		lv.pump("выход", func(m model) bool { return m.ed != cur || m.nvimDown })
	}
	lv.pump("сдался", func(m model) bool { return m.nvimDown && strings.Contains(m.err, "keeps exiting") })
}
