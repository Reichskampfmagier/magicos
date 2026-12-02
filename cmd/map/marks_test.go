package main

import (
	"image"
	"image/color"
	"math"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"magicos/internal/theme"
)

func digit(r rune, mod tea.KeyMod) tea.KeyPressMsg {
	k := tea.KeyPressMsg{Code: r, Mod: mod}
	if mod == 0 {
		k.Text = string(r)
	}
	return k
}

func letter(r rune) tea.KeyPressMsg { return tea.KeyPressMsg{Code: r, Text: string(r)} }

func TestMarkSlots(t *testing.T) {
	for i := range NMarks {
		if s, ok := markSlot(markKey(i)); !ok || s != i {
			t.Errorf("slot %d: %d %v", i, s, ok)
		}
	}
	if markKey(9) != "0" || markKey(0) != "1" {
		t.Error("keys")
	}
	if _, ok := markSlot("a"); ok {
		t.Error("letter is a slot")
	}
}

// Alt+цифра ставит метку, цифра прыгает, Backspace возвращает; пустой
// слот — ничего; замена вида сохраняет имя.
func TestMarkSetJump(t *testing.T) {
	m := navModel(kyiv)
	m = upd(m, digit('3', tea.ModAlt))
	if m.marks[2] == nil || m.marks[2].View != kyiv || m.marks.title(2) != "3" {
		t.Fatalf("set: %+v", m.marks[2])
	}
	far := view{Lat: 44.6, Lon: 33.5, Zoom: 15}
	m.view = far
	if got := upd(m, digit('5', 0)).view; got != far {
		t.Errorf("empty slot moved the map: %+v", got)
	}
	m = upd(m, digit('3', 0))
	if m.view != kyiv {
		t.Errorf("jump: %+v", m.view)
	}
	if m = upd(m, tea.KeyPressMsg{Code: tea.KeyBackspace}); m.view != far {
		t.Errorf("back: %+v", m.view)
	}
	m.marks[2].Name = "дом"
	m = upd(m, digit('3', tea.ModAlt))
	if m.marks[2].View != far || m.marks[2].Name != "дом" {
		t.Errorf("replace: %+v", m.marks[2])
	}
}

// Меню B: F — имя (пустое — снова номер), X — вопрос, Enter — очистить,
// Esc — только снять вопрос; цифра в меню — прыжок и меню закрывается.
func TestMarksMenu(t *testing.T) {
	m := navModel(kyiv)
	m = upd(m, digit('1', tea.ModAlt))
	m = upd(m, letter('b'))
	if m.menu != menuMarks {
		t.Fatal("menu not open")
	}
	m = upd(m, letter('f'))
	for _, r := range "дача 1" {
		m = upd(m, letter(r))
	}
	if !m.mk.editing || string(m.mk.text) != "дача 1" {
		t.Fatalf("field %q", string(m.mk.text))
	}
	m = upd(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.mk.editing || m.marks.title(0) != "дача 1" {
		t.Errorf("name %q", m.marks.title(0))
	}
	// Пустое имя — номер.
	m = upd(m, letter('f'))
	m = upd(m, tea.KeyPressMsg{Code: tea.KeyBackspace, Mod: tea.ModCtrl})
	m = upd(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.marks.title(0) != "1" {
		t.Errorf("empty name: %q", m.marks.title(0))
	}
	// X, X снова — ничего, Esc — снять.
	m = upd(m, letter('x'))
	m = upd(m, letter('x'))
	if m.mk.ask != "clear?" || m.marks[0] == nil {
		t.Fatalf("ask %q", m.mk.ask)
	}
	m = upd(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.mk.ask != "" || m.marks[0] == nil || m.menu != menuMarks {
		t.Errorf("esc: ask %q menu %v", m.mk.ask, m.menu)
	}
	// Цифра в меню — прыжок, меню закрывается.
	m.view = view{Lat: 10, Lon: 10, Zoom: 5}
	m = upd(m, digit('1', 0))
	if m.view != kyiv || m.menu != menuNone {
		t.Errorf("jump from menu: %+v %v", m.view, m.menu)
	}
	// X, Enter — очистить.
	m = upd(m, letter('b'))
	m = upd(m, letter('x'))
	m = upd(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.marks[0] != nil {
		t.Error("not cleared")
	}
}

func TestMarksFile(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	if ms, err := loadMarks(); err != nil || ms != (marks{}) {
		t.Fatalf("no file: %v %v", ms, err)
	}
	var ms marks
	ms[0] = &mark{View: kyiv}
	ms[9] = &mark{Name: "Севастополь", View: view{Lat: 44.6, Lon: 33.5, Zoom: 13}}
	if err := ms.save(); err != nil {
		t.Fatal(err)
	}
	got, err := loadMarks()
	if err != nil || got[0] == nil || *got[0] != *ms[0] || *got[9] != *ms[9] || got[5] != nil {
		t.Errorf("load: %v %v", got, err)
	}
}

// Ряд меток знаками (без графики): пустой — серый, заданный — зелёный, тот, где
// карта сейчас, — оранжевый; ячейки — отдельные (поля полуклетками),
// тесно — одни цифры.
func TestMarksRow(t *testing.T) {
	m := navModel(kyiv)
	m.gfx.state = gfxNone // знаками: без графики kitty
	st := m.st
	other := kyiv
	other.Zoom++
	m.marks[0] = &mark{View: kyiv}  // карта здесь
	m.marks[1] = &mark{View: other} // задана
	row := m.marksRow(st, 100)
	for _, want := range []string{st.Cell(theme.Paused, "1", true), st.MarkCell(theme.Active, "2"), st.Cell(theme.Inactive, "3", false)} {
		if !strings.Contains(row, want) {
			t.Errorf("row %q lacks %q", row, want)
		}
	}
	for w, want := range map[int]string{100: "▐1▌▐2▌▐3▌", 30: "▐1▌▐2▌▐3▌", 29: "1 2 3 4 5 6 7 8 9 0"} {
		got := ansi.Strip(m.marksRow(st, w))
		if !strings.HasPrefix(got, want) || lipgloss.Width(got) > w {
			t.Errorf("width %d: %q", w, got)
		}
	}
	// Карта сдвинулась — метка просто задана.
	m.view.Lat += 0.01
	if !strings.Contains(m.marksRow(st, 100), st.MarkCell(theme.Active, "1")) {
		t.Error("moved away: still current")
	}
}

// Метки — в линии под секцией mode справа, как координаты в нижней
// линии: с графикой — картинкой (квадраты), без неё — ячейками; без
// верхнего блока — нет.
func TestMarksInRule(t *testing.T) {
	m := navModel(kyiv)
	m.marks[0] = &mark{View: kyiv}
	bar := ansi.Strip(theme.PlaceholderCells(MarksBarID, 0, 0, marksCols(m.gfx.cw, m.gfx.ch)))
	for _, w := range []int{200, 85} {
		m.width, m.height = w, 30
		lines := strings.Split(ansi.Strip(m.render()), "\n")
		if rule := lines[TopH+1]; !strings.Contains(rule, "─ "+bar+" ─┼─ objects") {
			t.Errorf("window %d: %q", w, rule)
		}
	}
	m.gfx.state = gfxNone
	if row := ansi.Strip(m.marksRow(m.st, 100)); row != "▐1▌▐2▌▐3▌▐4▌▐5▌▐6▌▐7▌▐8▌▐9▌▐0▌" {
		t.Errorf("text mode: %q", row)
	}
	m.gfx.state = gfxOK
	m.set.HideTop = true
	if out := ansi.Strip(m.render()); strings.Contains(out, bar) {
		t.Error("shown without the top block")
	}
}

// Картинка меток: квадраты со стороной в строку без полей, между ними —
// прозрачно; цвет квадрата — по состоянию слота; картинку шлём, только
// когда она меняется.
func TestMarksBarImage(t *testing.T) {
	m := navModel(kyiv)
	m.marks[0] = &mark{View: kyiv}
	cw, ch := 9, 18
	img := marksBarImage(m.st, m.markLook, cw, ch)
	side, gap := marksSide(ch)
	if side != ch-2 || img.Rect.Dx() != marksCols(cw, ch)*cw {
		t.Fatalf("side %d, image %v", side, img.Rect)
	}
	x0 := (img.Rect.Dx() - (NMarks*side + (NMarks-1)*gap)) / 2
	bg0, _ := m.st.ButtonColors(theme.Paused, true)
	bg1, _ := m.st.ButtonColors(theme.Inactive, false)
	same := func(c, want color.Color) bool {
		r, g, b, _ := c.RGBA()
		R, G, B, _ := want.RGBA()
		return r>>8 == R>>8 && g>>8 == G>>8 && b>>8 == B>>8
	}
	if c := img.At(x0+1, 2); !same(c, bg0) {
		t.Errorf("slot 1 (map here): %v", c)
	}
	if c := img.At(x0+side+gap+1, 2); !same(c, bg1) {
		t.Errorf("slot 2 (empty): %v", c)
	}
	if a := img.NRGBAAt(x0+side+gap/2, ch/2).A; a != 0 {
		t.Errorf("gap not transparent: %d", a)
	}
	if m.syncMarksBar() == nil || m.syncMarksBar() != nil {
		t.Error("sent not once")
	}
}

// Метки на карте: в кадре — те, что попали в него; где карта сейчас —
// текущая (в центре); подписи их обходят; кадр перерисовывается, когда
// метки меняются.
func TestMarksOnMap(t *testing.T) {
	m := navModel(kyiv)
	o := kyiv
	o.Lon += 0.03
	far := kyiv
	far.Lon += 50
	m.marks[0], m.marks[2], m.marks[5] = &mark{View: kyiv}, &mark{View: o}, &mark{View: far}
	spots := markSpots(m.marks, kyiv, 400, 200, 1)
	if len(spots) != 2 || !spots[0].cur || spots[0].x != 200 || spots[0].y != 100 || spots[1].cur || spots[1].key != "3" {
		t.Fatalf("spots %+v", spots)
	}
	src := m.mapSrc()
	img := mapImage(m.st, kyiv, 40, 10, 10, 20, src)
	// Кадр 40×10 клеток по 10×20 — те же 400×200 пикселей; кольцо — справа
	// от центра метки.
	r := int(math.Round(markRingR * 20.0 / 18))
	if c := img.NRGBAAt(int(spots[1].x)+r, int(spots[1].y)); c.A == 0 {
		t.Errorf("no ring at the mark: %v", c)
	}
	k1, _ := m.wantFrame()
	m.marks[3] = &mark{View: o}
	if k2, _ := m.wantFrame(); k1.key == k2.key {
		t.Error("frame key ignores marks")
	}
}

// Цифра метки — ровно посередине кольца (по нарисованному, ±1 пиксель).
func TestMarkDigitCentered(t *testing.T) {
	st := theme.New(true)
	k := 22.0 / 18
	inner := (markRingR - markRingEdge/2) * k // внутри кольца с обводкой — только цифра
	for i := range NMarks {
		img := image.NewNRGBA(image.Rect(0, 0, 40, 40))
		drawMarks(img, st, []markSpot{{20, 20, markKey(i), false}}, k)
		box := image.Rectangle{}
		for y := range 40 {
			for x := range 40 {
				if math.Hypot(float64(x)+0.5-20.5, float64(y)+0.5-20.5) < inner-1 && img.NRGBAAt(x, y).A > 0 {
					box = box.Union(image.Rect(x, y, x+1, y+1))
				}
			}
		}
		cx, cy := float64(box.Min.X+box.Max.X)/2, float64(box.Min.Y+box.Max.Y)/2
		if math.Abs(cx-20.5) > 1 || math.Abs(cy-20.5) > 1 {
			t.Errorf("digit %s: centre %v,%v (box %v)", markKey(i), cx, cy, box)
		}
	}
}
