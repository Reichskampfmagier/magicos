package main

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// TestModelView — модель должна показывать все строки, включая os,
// uptime и load. Сверху — строка вкладок, потом заголовок «кто и где»
// и черта.
func TestModelView(t *testing.T) {
	m := newModel(MiniConfig{}, false)
	mm, _ := m.Update(tea.WindowSizeMsg{Width: 120})
	m = mm.(model)

	// Статические значения уже на месте. Средовые строки (wm, layout,
	// display) здесь не проверяются: они появляются только под композитором.
	v := m.View().Content
	lines := strings.Split(v, "\n")
	if !strings.Contains(lines[0], "superfetch") || !strings.Contains(lines[0], "system") || !strings.Contains(lines[0], "hardware") {
		t.Errorf("первая строка — не имя и вкладки: %q", lines[0])
	}
	if !strings.Contains(lines[1], "@") {
		t.Errorf("вторая строка — не «кто и где»: %q", lines[1])
	}
	if !strings.Contains(lines[2], "----") {
		t.Errorf("третья строка — не черта: %q", lines[2])
	}
	for _, key := range []string{"os:", "kernel:", "arch:", "shell:"} {
		if !strings.Contains(v, key) {
			t.Errorf("в первом кадре нет %q", key)
		}
	}

	// Тик → сбор динамических значений в фоне.
	mm, cmd := m.Update(tickMsg(time.Now()))
	m = mm.(model)
	if cmd == nil {
		t.Fatal("на тик должна быть команда сбора")
	}
	msg := cmd()
	dm, ok := msg.(dataMsg)
	if !ok {
		t.Fatalf("команда вернула %T, а не dataMsg", msg)
	}
	mm, _ = m.Update(dm)
	m = mm.(model)

	v = m.View().Content
	for _, key := range []string{"uptime:"} {
		if !strings.Contains(v, key) {
			t.Errorf("после тика нет %q", key)
		}
	}
	t.Logf("кадр:\n%s", strip(v))
}

// TestMiniBlockNarrow — миниатюра прячется, когда окно уже её (иначе
// область заполнителей рваная и kitty рисует распадком), и видна, когда
// помещается. Порог считается из самой модели, так тест не зависит ни от
// размера клетки терминала, ни от железа.
func TestMiniBlockNarrow(t *testing.T) {
	t.Setenv("KITTY_WINDOW_ID", "1")
	m := newModel(MiniConfig{Sockets: 2, Slots: 8, Sticks: 4}, true)

	_, cols := m.miniLines()
	if cols <= 0 {
		t.Fatal("в kitty миниатюра должна быть")
	}

	// Узкое окно: уже миниатюры — прячется.
	mm, cmd := m.Update(tea.WindowSizeMsg{Width: cols - 1})
	m = drain(mm.(model), cmd)
	if lines, c := m.miniBlock(); c != 0 || lines != nil {
		t.Errorf("узкое окно: миниатюра должна прятаться, получено %d клеток", c)
	}

	// Ровно в размер: видна, строки — одинаковые заполнители.
	mm, cmd = m.Update(tea.WindowSizeMsg{Width: cols})
	m = drain(mm.(model), cmd)
	lines, c := m.miniBlock()
	if c != cols {
		t.Fatalf("широкое окно: ждали %d клеток миниатюры, получено %d", cols, c)
	}
	ph := string(rune('\U0010EEEE'))
	for i, s := range lines {
		if n := strings.Count(s, ph); n != cols {
			t.Errorf("строка %d: %d заполнителей, ждали %d", i, n, cols)
		}
	}
}

// TestTabs — ←→ переключает вкладки: system — сводка, hardware —
// миниатюра и столбик железа. Верхняя строка одинакова на обеих.
func TestTabs(t *testing.T) {
	t.Setenv("KITTY_WINDOW_ID", "1")
	m := newModel(MiniConfig{Sockets: 2, Slots: 8, Sticks: 4}, true)
	_, cols := m.miniLines()
	if cols <= 0 {
		t.Fatal("в kitty миниатюра должна быть")
	}
	mm, cmd := m.Update(tea.WindowSizeMsg{Width: cols + 10})
	m = drain(mm.(model), cmd)

	// system: сводка на месте, железа нет. Проверяем kernel: — у железа
	// такого ключа нет (а «os:» есть внутри «bios:»).
	if v := m.View().Content; !strings.Contains(v, "kernel:") || strings.Contains(v, "dimm:") {
		t.Errorf("на вкладке system должна быть сводка и не должно быть dimm:")
	}

	// → hardware: сводки нет, миниатюра есть.
	mm, cmd = m.Update(tea.KeyPressMsg{Code: tea.KeyRight})
	m = drain(mm.(model), cmd)
	v := m.View().Content
	if strings.Contains(v, "kernel:") {
		t.Errorf("на вкладке hardware сводки быть не должно")
	}
	if !strings.Contains(v, string(rune('\U0010EEEE'))) {
		t.Errorf("на вкладке hardware должна быть миниатюра")
	}

	// → возвращается на system.
	mm, cmd = m.Update(tea.KeyPressMsg{Code: tea.KeyRight})
	m = drain(mm.(model), cmd)
	if v := m.View().Content; !strings.Contains(v, "kernel:") {
		t.Errorf("←→ должен возвращать на вкладку system")
	}
}

// TestHardwareColumn — столбик железа на том же отступе, что и строки
// сводки (решение автора): миниатюры нет (картинок терминала нет), отступ
// aw=0 — ключи обеих вкладок с колонки 2 (aw + два пробела).
func TestHardwareColumn(t *testing.T) {
	t.Setenv("KITTY_WINDOW_ID", "")
	t.Setenv("TERM", "xterm") // тесты внутри kitty: картинки выключены
	m := newModel(MiniConfig{}, false)
	mm, _ := m.Update(tea.WindowSizeMsg{Width: 200})
	m = mm.(model)

	// Тик → динамические строки, в том числе dimm: (она есть всегда:
	// нет кэша — строка «—»).
	mm, cmd := m.Update(tickMsg(time.Now()))
	msg := cmd()
	dm, ok := msg.(dataMsg)
	if !ok {
		t.Fatalf("команда вернула %T, а не dataMsg", msg)
	}
	mm, _ = m.Update(dm)
	m = mm.(model)

	// Отступ строк system: ключи столбика сводки.
	sysIndent := -1
	for _, line := range strings.Split(m.View().Content, "\n") {
		if i := strings.Index(ansi.Strip(line), "kernel:"); i >= 0 {
			sysIndent = i
			break
		}
	}
	if sysIndent < 0 {
		t.Fatal("на вкладке system нет строки kernel:")
	}

	// → hardware: dimm: — на том же отступе, что и сводка.
	mm, cmd = m.Update(tea.KeyPressMsg{Code: tea.KeyRight})
	m = drain(mm.(model), cmd)

	found := false
	for _, line := range strings.Split(m.View().Content, "\n") {
		if i := strings.Index(ansi.Strip(line), "dimm:"); i >= 0 {
			found = true
			if i != sysIndent {
				t.Errorf("dimm: с колонки %d, ждали отступ system=%d: %q", i, sysIndent, line)
			}
		}
	}
	if !found {
		t.Errorf("на вкладке hardware нет строки dimm:")
	}
}

// drain проигрывает команды доставки: tea.RawMsg уходит обратно в модель —
// значит, картинки уже у терминала и заполнители в кадре настоящие.
func drain(m model, cmd tea.Cmd) model {
	for cmd != nil {
		msg := cmd()
		cmd = nil
		switch v := msg.(type) {
		case tea.BatchMsg:
			for _, c := range v {
				m = drain(m, c)
			}
		case tea.RawMsg:
			mm, c := m.Update(v)
			m, cmd = mm.(model), c
		}
	}
	return m
}

func strip(s string) string {
	var b strings.Builder
	for _, line := range strings.Split(s, "\n") {
		b.WriteString(strings.TrimSpace(line) + "\n")
	}
	return b.String()
}

// TestRowKeys — подписи строк значения: при нескольких значениях ключ
// получает номер (display1, display2), у диска подписи даёт коллектор.
func TestRowKeys(t *testing.T) {
	c := collector{key: "display"}
	if got := rowKeys(c, 1); len(got) != 1 || got[0] != "display" {
		t.Errorf("одно значение: %q, ждали [display]", got)
	}
	got := rowKeys(c, 2)
	if len(got) != 2 || got[0] != "display1" || got[1] != "display2" {
		t.Errorf("два значения: %q, ждали [display1 display2]", got)
	}

	d := collector{key: "disk", keysFn: func() []string { return []string{"disk(/)", "disk(/home)"} }}
	if got := rowKeys(d, 2); len(got) != 2 || got[0] != "disk(/)" || got[1] != "disk(/home)" {
		t.Errorf("подписи диска: %q", got)
	}
	// Гонка: подписей не совпало с числом значений — нумерация.
	if got := rowKeys(d, 3); len(got) != 3 || got[0] != "disk1" {
		t.Errorf("несовпадение подписей: %q, ждали нумерацию", got)
	}
}

// TestCollapse — одинаковые значения схлопываются в одно с числом «Nx»,
// порядок первого появления сохраняется.
func TestCollapse(t *testing.T) {
	got := collapse([]string{"Samsung · 16 GiB", "Samsung · 16 GiB", "859B · 8 GiB"})
	want := []string{"2x Samsung · 16 GiB", "859B · 8 GiB"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("схлопывание дало %q, ждали %q", got, want)
	}

	// Одинаковые значения не рядом: считаем все вхождения.
	got = collapse([]string{"A", "B", "A"})
	want = []string{"2x A", "B"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("схлопывание дало %q, ждали %q", got, want)
	}

	// Разные значения и один элемент — без числа.
	got = collapse([]string{"A", "B"})
	if strings.Join(got, "|") != "A|B" {
		t.Errorf("разные значения изменились: %q", got)
	}
	if got = collapse([]string{"A"}); len(got) != 1 || got[0] != "A" {
		t.Errorf("один элемент изменился: %q", got)
	}
}
