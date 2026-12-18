package main

import (
	"bytes"
	"fmt"
	"image/color"
	"image/png"
	"math"
	"strings"

	tea "charm.land/bubbletea/v2"

	"magicos/internal/theme"
)

// Значок arkancrypt — по макету docs/arkancrypt — значок.html: круглый
// сейф с тремя корпусами (через 120°), в каждом — штырь. Запечатан —
// штыри задвинуты, метка ядра наверху; открыт — штыри выдвинуты, ядро
// повёрнуто на 60°. Цвета — цвет состояния: тёмные детали — IconDark,
// контур — IconLight, прорези — фон терминала.
//
// Анимация — как во всех утилитах, а не как в макете: идёт процесс —
// значок резко гаснет до тусклого серого и загорается раз в полсекунды
// (theme.ProgressOn), без плавной пульсации. Открывается — штыри ещё
// задвинуты, закрывается — ещё выдвинуты.
//
// Значок — картинка в ячейках текста (theme.Pics, заполнители kitty), растр
// под настоящий размер знака. Без картинок — крупный глиф состояния.

// Геометрия — в координатах макета (y вниз, центр сейфа — 0, 0).
const (
	// Видимая часть: прорези под штыри — цвета фона, их не видно, поэтому
	// края — по корпусам, контуру и штырям (TestIconExtents). Центр — один
	// для обоих видов, посередине запечатанного: сверху и снизу от корпуса
	// поровну, при открытии значок не сдвигается, выдвинутый верхний штырь
	// просто ближе к краю. Размер — чтобы он помещался.
	iconHalfW                = 254.75         // полширины (открытый)
	iconHalfWShut            = 220.25         // полширины (запечатан)
	iconTopShut, iconBotShut = -248.0, 145.75 // запечатан: верх и низ
	iconTopOpen, iconBotOpen = -288.0, 153.25 // открыт
	iconCY                   = (iconTopShut + iconBotShut) / 2
	iconHalfH                = iconCY - iconTopOpen // от центра до верхнего штыря
	iconMargin               = 24.0                 // воздух вокруг в строчном виде
	iconLine                 = 3.5                  // толщина контура и бороздки
)

// iconPlace — где рисунок в картинке: точка центра сейфа (0, 0 макета) в
// пикселях и пикселей на единицу макета.
type iconPlace struct{ x, y, k float64 }

// fitPlace — рисунок по центру картинки w×h с воздухом margin (в единицах
// макета) со всех сторон.
func fitPlace(w, h, margin float64) iconPlace {
	k := min(w/(2*iconHalfW+2*margin), h/(2*iconHalfH+2*margin))
	return iconPlace{w / 2, h/2 - k*iconCY, k}
}

// housing — корпус штыря (до поворота): шестиугольник.
var housing = [][2]float64{{-58, -125.8}, {-58, -182.43}, {-34, -224}, {34, -224}, {58, -182.43}, {58, -125.8}}

var pinTurns = []float64{0, 120, 240}

// rot — точка (x, y), повёрнутая на -deg: так фигура, повёрнутая на deg,
// проверяется в своих координатах.
func rot(x, y, deg float64) (float64, float64) {
	a := -deg * math.Pi / 180
	s, c := math.Sin(a), math.Cos(a)
	return x*c - y*s, x*s + y*c
}

// sdBox — расстояние со знаком (внутри — меньше нуля) до прямоугольника.
func sdBox(x, y, x0, y0, w, h float64) float64 {
	cx, cy := x0+w/2, y0+h/2
	qx, qy := math.Abs(x-cx)-w/2, math.Abs(y-cy)-h/2
	out := math.Hypot(max(qx, 0), max(qy, 0))
	return out + min(max(qx, qy), 0)
}

// sdPoly — расстояние со знаком до многоугольника.
func sdPoly(x, y float64, pts [][2]float64) float64 {
	d, inside := math.Inf(1), false
	for i := range pts {
		a, b := pts[i], pts[(i+1)%len(pts)]
		ex, ey := b[0]-a[0], b[1]-a[1]
		t := min(max(((x-a[0])*ex+(y-a[1])*ey)/(ex*ex+ey*ey), 0), 1)
		d = min(d, math.Hypot(x-a[0]-t*ex, y-a[1]-t*ey))
		if (a[1] > y) != (b[1] > y) && x < a[0]+(y-a[1])*ex/ey {
			inside = !inside
		}
	}
	if inside {
		return -d
	}
	return d
}

// sdHousings — расстояние до трёх корпусов.
func sdHousings(x, y float64) float64 {
	d := math.Inf(1)
	for _, t := range pinTurns {
		rx, ry := rot(x, y, t)
		d = min(d, sdPoly(rx, ry, housing))
	}
	return d
}

// iconPNG — картинка w×h пикселей, рисунок — в месте at: цвет c, фон bg,
// open — штыри выдвинуты.
func iconPNG(w, h int, at iconPlace, c, bg color.Color, open bool) []byte {
	p := theme.NewPicture(w, h)
	k, ox, oy := at.k, at.x, at.y
	// shape — фигура с расстоянием sd (в единицах макета) цветом col.
	shape := func(col color.Color, sd func(x, y float64) float64) {
		p.Fill(0, 0, float64(w), float64(h), col, func(px, py float64) float64 {
			d := sd((px-ox)/k, (py-oy)/k) * k
			return min(max(0.5-d, 0), 1)
		})
	}
	dark, light := theme.IconDark(c), theme.IconLight(c)
	circle := func(r float64) func(x, y float64) float64 {
		return func(x, y float64) float64 { return math.Hypot(x, y) - r }
	}

	shape(dark, sdHousings)
	shape(c, circle(144))
	shape(dark, circle(104))
	shape(c, circle(64))
	mark := 0.0
	if open {
		mark = 60
	}
	shape(dark, func(x, y float64) float64 {
		rx, ry := rot(x, y, mark)
		return sdBox(rx, ry, -8, -65, 16, 27)
	})
	shape(bg, func(x, y float64) float64 { return math.Abs(math.Hypot(x, y)-124) - iconLine/2 })
	// Контур — граница сейфа вместе с корпусами.
	shape(light, func(x, y float64) float64 {
		return math.Abs(min(math.Hypot(x, y)-144, sdHousings(x, y))) - iconLine/2
	})
	pinY := -248.0
	if open {
		pinY = -288
	}
	for _, t := range pinTurns {
		shape(bg, func(x, y float64) float64 {
			rx, ry := rot(x, y, t)
			return sdBox(rx, ry, -14.5, -291.5, 29, 211)
		})
		shape(c, func(x, y float64) float64 {
			rx, ry := rot(x, y, t)
			return sdBox(rx, ry, -11, pinY, 22, 164)
		})
	}
	var b bytes.Buffer
	png.Encode(&b, p.Image())
	return b.Bytes()
}

// iconID — первый номер картинок значка у терминала.
const iconID = 0xA4C000

// iconLook — как выглядит значок сейчас: цвет и штыри.
type iconLook struct {
	c    color.Color
	open bool
}

// iconOpen — штыри выдвинуты: архив открыт хоть наполовину. Пока
// открывается — ещё задвинуты, пока закрывается — ещё выдвинуты.
func (m model) iconOpen() bool {
	doing := m.working
	if doing == "" {
		doing = m.snap.doing
	}
	switch doing {
	case "opening", "creating", "backing up", "restoring":
		return false
	case "closing", "updating":
		return true
	}
	return m.snap.s.Stage != stClosed && !m.snap.s.Other
}

// icon — значок в момент now: идёт процесс — горит или погас.
func (m model) icon(lit bool) iconLook {
	state, _ := m.view()
	c := m.stateColor(m.st, state)
	if state == theme.Progress && !lit {
		c = m.st.Gray[0]
	}
	return iconLook{c: c, open: m.iconOpen()}
}

func (l iconLook) key(box iconBox, cw, ch int, bg color.Color) string {
	r, g, b, _ := l.c.RGBA()
	br, bgc, bb, _ := bg.RGBA()
	return fmt.Sprintf("%02x%02x%02x/%02x%02x%02x/%v/%dx%d/%v/%dx%d", r>>8, g>>8, b>>8, br>>8, bgc>>8, bb>>8, l.open, box.cols, box.rows, box.framed, cw, ch)
}

// iconBox — место значка в знаках; cols 0 — значка нет. framed — в окне,
// у рамки.
type iconBox struct {
	cols, rows int
	framed     bool
}

// iconBox — где значок в этом виде: в окне — справа на всю высоту, в
// строчном виде — квадрат у строк состояния.
func (m model) iconBox() iconBox {
	w, h := m.width, m.height
	if m.window {
		if w <= 0 || h <= 0 {
			w, h = WindowCols, WindowRows
		}
		ih := max(h-2, 0)
		if m.shownKey != nil { // ключ восстановления — целиком, значок уступает место
			return iconBox{0, ih, true}
		}
		return iconBox{max(min(framedCols(ih), w-2-WindowText), 0), ih, true}
	}
	return iconBox{iconW(headRows), headRows, false}
}

// cell — размер знака в пикселях; без терминала — примерное отношение.
func cell() (cw, ch float64) {
	if w, h := theme.CellSize(); w > 0 && h > 0 {
		return float64(w), float64(h)
	}
	return 1, 2.1 // знак примерно вдвое выше, чем шире
}

// В окне значок — на всю высоту строк: выдвинутый верхний штырь доходит
// до края места ровно (конец у него плоский, ничего не срезано), так что
// от линии рамки до него полстроки. Запечатанный сейф — по центру по
// высоте, и справа от него до линии рамки столько же, сколько сверху и
// снизу: g = ch/2 + (высота/2 − (iconCY − iconTopShut)·k). Линия рамки
// стоит посередине знака: сверху — ch/2 от места, справа — cw/2.
//
// Нужная ширина места: открытый слева (iconHalfW·k), запечатанный справа
// (iconHalfWShut·k) и отступ g − cw/2 — то есть framedSpan·k + ch/2 +
// высота/2 − cw/2.
const framedSpan = iconHalfW + iconHalfWShut - (iconCY - iconTopShut)

// framedCols — ширина места под значок в окне высотой ih строк.
func framedCols(ih int) int {
	cw, ch := cell()
	half := float64(ih) * ch / 2
	return int(math.Ceil((framedSpan*half/iconHalfH + ch/2 + half - cw/2) / cw))
}

// framedPlace — рисунок в месте box (окно). Места меньше нужного (знак
// терминала уже обычного) — рисунок мельче, правило отступов то же.
func framedPlace(box iconBox, cw, ch float64) iconPlace {
	half := float64(box.rows) * ch / 2
	w := float64(box.cols) * cw
	k := min(half/iconHalfH, max(w-ch/2-half+cw/2, 0)/framedSpan)
	g := ch/2 + half - (iconCY-iconTopShut)*k
	return iconPlace{w + cw/2 - g - iconHalfWShut*k, half - k*iconCY, k}
}

// iconSpecs — картинки, которые нужны сейчас: значок, а пока идёт
// процесс — и погасший кадр.
func (m model) iconSpecs() []theme.PicSpec {
	box := m.iconBox()
	cw, ch := theme.CellSize()
	if m.pics == nil || !m.graphics || cw <= 0 || ch <= 0 || box.cols <= 0 || box.rows <= 0 {
		return nil
	}
	bg := m.st.Bg
	var out []theme.PicSpec
	for _, lit := range []bool{true, false} {
		l := m.icon(lit)
		out = append(out, theme.PicSpec{
			Key: l.key(box, cw, ch, bg), Cols: box.cols, Rows: box.rows,
			Draw: func() []byte {
				pw, ph := box.cols*cw, box.rows*ch
				if box.framed {
					return iconPNG(pw, ph, framedPlace(box, float64(cw), float64(ch)), l.c, bg, l.open)
				}
				return iconPNG(pw, ph, fitPlace(float64(pw), float64(ph), iconMargin), l.c, bg, l.open)
			},
		})
		if state, _ := m.view(); state != theme.Progress {
			break
		}
	}
	return out
}

// syncIcon — передать терминалу картинки значка, которых у него нет.
func (m model) syncIcon() tea.Cmd { return m.pics.Sync(m.iconSpecs()) }

// iconRows — строки значка: картинка (если она уже у терминала) или
// крупный глиф по центру. Ширина — box.cols.
func (m model) iconRows(st theme.Styles, box iconBox) []string {
	rows := make([]string, box.rows)
	if box.cols <= 0 {
		return rows
	}
	specs := m.iconSpecs()
	if len(specs) > 0 {
		key := specs[0].Key
		if len(specs) > 1 && !theme.ProgressOn(m.now) {
			key = specs[1].Key
		}
		if id := m.pics.View(key); id != 0 {
			for i := range rows {
				rows[i] = theme.PlaceholderRow(id, i, box.cols)
			}
			return rows
		}
	}
	state, _ := m.view()
	big := theme.BigGlyph(theme.Glyph(state))
	top := (box.rows - len(big)) / 2
	left := max((box.cols-theme.BigGlyphW)/2, 0)
	for i := range rows {
		rows[i] = strings.Repeat(" ", box.cols)
		if j := i - top; j >= 0 && j < len(big) {
			rows[i] = strings.Repeat(" ", left) + fg(m.stateColor(st, state), big[j]) + strings.Repeat(" ", max(box.cols-left-theme.BigGlyphW, 0))
		}
	}
	return rows
}
