package main

import (
	"bytes"
	"fmt"
	"image/png"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// graphic — окно, как в kitty: клетка 10×20, картинки доходят сразу.
func graphic(lv *live) {
	lv.m.open = true
	lv.m.cw, lv.m.ch, lv.m.bgKnown = 10, 20, true
	lv.m.ed.lua(highlightLua, hlGroups(lv.m.st))
}

func big(n int) func(model) bool {
	return func(m model) bool { return len(m.headsOn(m.layout())) == n }
}

const headed = "начало\n# Большой заголовок\nпервый\n## Второй **уровень**\nвторой\n##### Мелкий\nтретий\n- # в списке\n"

// Заголовок — картинкой на две строки, текст ниже — под ней; строки кадра
// целы; курсор и мышь попадают в свою букву.
func TestNvimBigHeads(t *testing.T) {
	lv := newLive(t, headed, 140, 18)
	graphic(lv)
	lv.pump("два крупных заголовка", big(2))
	l := lv.m.layout()
	hs := lv.m.headsOn(l)
	if hs[0].row != 1 || hs[0].rows != 2 || hs[0].text(0) != "Большой заголовок" || hs[1].text(0) != "Второй уровень" || hs[1].level != 2 {
		t.Fatalf("заголовки: %+v", hs)
	}
	lv.shows(3, "первый")
	lv.shows(6, "второй")
	lv.shows(7, "Мелкий") // обычного размера, без пустой строки
	lv.shows(8, "третий")
	rows := strings.Split(lv.m.render(), "\n")
	for i, r := range rows[:len(rows)-1] {
		if w := ansi.StringWidth(r); w != 140 {
			t.Errorf("строка %d шириной %d", i, w)
		}
	}
	if strings.Contains(ansi.Strip(lv.m.render()), "Большой") {
		t.Error("заголовок нарисован и картинкой, и текстом")
	}

	// read: курсор на крупной букве.
	lv.press("down right right right")
	lv.pump("курсор на 4-й букве", func(m model) bool {
		c := m.cursor()
		return m.pos == [2]int{2, 6} && c != nil && c.X == l.textX+6 && c.Y == 1+2
	})
	// Клик в букву крупного заголовка: 5-я буква — столбцы 8 и 9.
	ms := tea.Mouse{X: l.textX + 9, Y: 2, Button: tea.MouseLeft}
	lv.update(tea.MouseClickMsg(ms))
	lv.update(tea.MouseReleaseMsg(ms))
	lv.pump("клик", func(m model) bool { return m.pos == [2]int{2, 7} })
}

// write: на строке с курсором заголовок обычный, с #, а текст ниже не
// прыгает; ушли — снова крупный. Выделение — тоже обычный.
func TestNvimBigHeadsWrite(t *testing.T) {
	lv := newLive(t, headed, 140, 18)
	graphic(lv)
	lv.pump("крупные", big(2))
	lv.write()
	lv.press("down")
	lv.pump("обычный под курсором", big(1))
	lv.shows(1, "# Большой заголовок")
	lv.shows(3, "первый")
	lv.press("down")
	lv.pump("снова крупный", big(2))
	lv.press("shift+up shift+up")
	lv.pump("под выделением обычный", big(1))
	lv.press("down down alt+up") // «первый» → ######
	lv.settle()
	lv.press("alt+up alt+up alt+up down down")
	lv.pump("новый крупный", big(3))
}

// Длинный заголовок переносится по словам, места под него хватает.
func TestNvimBigHeadsWrap(t *testing.T) {
	long := strings.TrimSpace(strings.Repeat("длинное слово ", 9)) // 125 знаков: обычным — 2 строки, крупным — 4
	for level := 1; level <= len(HeadScales); level++ {
		lv := newLive(t, "начало\n"+strings.Repeat("#", level)+" "+long+"\nконец\n", 140, 18)
		graphic(lv)
		lv.pump(fmt.Sprint("крупный, уровень ", level), big(1))
		b := lv.m.headsOn(lv.m.layout())[0]
		var all []string
		for i, x := range b.lines {
			all = append(all, b.text(i))
			if c := headCols(b.chars[x[0]:x[1]], level); c > TextWMax {
				t.Errorf("уровень %d: строка шириной %d", level, c)
			}
		}
		if got := strings.Join(all, " "); got != long || b.rows != 2*len(b.lines) {
			t.Errorf("уровень %d: %q, строк %d на %d", level, got, b.rows, len(b.lines))
		}
		lv.shows(1+b.rows, "конец")
	}
}

// Запасной вид: без картинок места под заголовком нет; знака нет в шрифте —
// обычный текст.
func TestNvimBigHeadsFallback(t *testing.T) {
	lv := newLive(t, headed, 140, 18)
	lv.pump("текст", screenHas("третий"))
	lv.shows(1, "Большой заголовок")
	lv.shows(2, "первый")

	lv = newLive(t, "начало\n# Эмодзи 🦀\nконец\n", 140, 18)
	graphic(lv)
	lv.pump("место под заголовок", func(m model) bool { return lv.row(3) == "конец" })
	lv.settle()
	if !big(0)(lv.m) || !strings.Contains(lv.row(1), "Эмодзи") {
		t.Errorf("заголовок с эмодзи: %q", lv.row(1))
	}
}

// Прокрутка, пока длинная заметка листается: каждый целиком видимый
// заголовок — крупный, лишние картинки не копятся. База закрылась — картинок
// с текстом у терминала не остаётся.
func TestNvimBigHeadsScroll(t *testing.T) {
	var b strings.Builder
	for i := 1; i <= 500; i++ {
		fmt.Fprintf(&b, "## Раздел %d\nтекст\n", i)
	}
	lv := newLive(t, b.String(), 140, 18)
	graphic(lv)
	lv.pump("крупные", func(m model) bool { return len(m.headsOn(m.layout())) >= 4 })
	for range 60 {
		lv.press("ctrl+f")
	}
	lv.wait(300 * time.Millisecond)
	if n := len(lv.m.headsOn(lv.m.layout())); n < 4 {
		t.Errorf("после прокрутки крупных %d:\n%s", n, lv.m.scr.text())
	}
	if n := len(lv.m.headPics.used); n > HeadPicsMax+100 {
		t.Errorf("картинок у терминала %d", n)
	}
	lv.m = lv.m.baseClosed()
	lv.update(savedMsg{})
	lv.wait(100 * time.Millisecond)
	lv.update(savedMsg{})
	if n := len(lv.m.headPics.used); n != 0 {
		t.Errorf("база закрыта, а картинок осталось %d", n)
	}
}

// Картинка нужного размера и не пустая.
func TestDrawHead(t *testing.T) {
	for level := 1; level <= len(HeadScales); level++ {
		chars := headChars("Щётка  Jgy")
		cols := headCols(chars, level)
		img, err := png.Decode(bytes.NewReader(drawHead(chars, HeadScales[level-1], cols, 10, 20, sized(settings{}, 80, 20).st.Gray[3])))
		if err != nil || img.Bounds().Dx() != cols*10 || img.Bounds().Dy() != 40 {
			t.Fatalf("уровень %d: %v %v", level, img.Bounds(), err)
		}
		ink := 0
		for y := range 40 {
			for x := range cols * 10 {
				if _, _, _, a := img.At(x, y).RGBA(); a > 0 {
					ink++
				}
			}
		}
		if ink < 100 {
			t.Errorf("уровень %d: закрашено %d", level, ink)
		}
	}
}

// Перенос по словам: счёт тот же, что в format.lua.
func TestWrapHeadLikeLua(t *testing.T) {
	for _, c := range []struct {
		text  string
		width int
		want  []string
	}{
		{"один два три", 8, []string{"один два", "три"}},
		{"один два три", 7, []string{"один", "два три"}},
		{"длинноеслово да", 5, []string{"длинн", "оесло", "во да"}},
		{"日本語 да", 4, []string{"日本", "語", "да"}},
		{"а", 1, []string{"а"}},
	} {
		chars := headChars(c.text)
		var got []string
		for _, x := range wrapHead(chars, c.width) {
			got = append(got, bigHead{chars: chars, lines: [][2]int{x}}.text(0))
		}
		if fmt.Sprint(got) != fmt.Sprint(c.want) {
			t.Errorf("%q по %d: %q, want %q", c.text, c.width, got, c.want)
		}
	}
}

// Простой клик — не выделение, хотя буквы под мышью сдвинулись: крупный
// заголовок стал обычным, у жирного открылись знаки. Протянули — выделение.
func TestNvimClickNoSelect(t *testing.T) {
	lv := newLive(t, headed+"слово **жирное слово** конец\n", 140, 18)
	graphic(lv)
	lv.pump("крупные", big(2))
	lv.write()
	l := lv.m.layout()
	lv.shows(10, "слово жирное слово конец")
	mouse := func(x, y int) tea.Mouse { return tea.Mouse{X: l.textX + x, Y: 1 + y, Button: tea.MouseLeft} }
	for _, c := range []struct {
		x, y, dx int
		want     [2]int
	}{
		{20, 1, 0, [2]int{2, 13}}, // # Большой заголовок: 11-я буква
		{20, 4, 1, [2]int{4, 17}}, // ## Второй уровень: мышь дрогнула
		{10, 10, 0, [2]int{9, 13}},
	} {
		lv.press("ctrl+home")
		lv.pump("крупные снова", big(2))
		lv.update(tea.MouseClickMsg(mouse(c.x, c.y)))
		lv.settle()
		if c.dx != 0 {
			lv.update(tea.MouseMotionMsg(mouse(c.x+c.dx, c.y)))
		}
		lv.update(tea.MouseReleaseMsg(mouse(c.x+c.dx, c.y)))
		lv.settle()
		if lv.m.scr.mode != "insert" || lv.m.pos != c.want {
			t.Errorf("клик %d,%d: режим %q, курсор %v, want %v", c.x, c.y, lv.m.scr.mode, lv.m.pos, c.want)
		}
	}
	lv.update(tea.MouseClickMsg(mouse(2, 3)))
	lv.update(tea.MouseMotionMsg(mouse(5, 3)))
	lv.update(tea.MouseReleaseMsg(mouse(5, 3)))
	lv.pump("выделение мышью", func(m model) bool { return strings.HasPrefix(m.scr.mode, "visual") })
	if s := lv.m.scr.text(); strings.Contains(s, "~") {
		t.Errorf("«~» под текстом:\n%s", s)
	}
}
