package main

import (
	"bytes"
	"fmt"
	"image/color"
	"image/png"
	"math"
	"strings"

	"charm.land/lipgloss/v2"

	"magicos/internal/theme"
)

// Картинка диска справа от списка в шаге space — значок из тонких линий
// по макету «hdd — иконка». Корпус и всё, что на нём (винты, разъёмы,
// головка), всегда зелёные. Внутри — куски диска по порядку, сверху (у hdd —
// от верха по часовой стрелке) — начало диска. Вид — по типу диска:
//   - nvme — планка M.2: вырез под винт сверху, контакты с ключом снизу,
//     куски — полосами вдоль всей платы (без чипов: так больше места);
//   - ssd — коробка 2,5" с разъёмами SATA снизу, куски — полосами;
//   - hdd — коробка с пластиной: куски — сектора поперёк дорожек, сбоку —
//     головка в покое.
//
// Цвет куска — его состояние:
//   - раздел — фиолетовый (Busy), смонтирован — тёмный насыщенный
//     фиолетовый (BusyDeep);
//   - свободно — оранжевый пунктир (Paused);
//   - под Linux — зелёный (Active);
//   - к удалению — красный контур с ×.
//
// Залитые полосы ssd и nvme — с блоками (тёмные черты поперёк), кусок под
// курсором залит ярче. Размер куска — по его доле, но не меньше видимого:
// маленький раздел EFI тоже виден. Под картинкой — тип и размер диска.
//
// Поле координат — 100×130, как в макете; nvme шириной 50 — по центру.

const (
	diskPicID   = 0x10C300
	diskPicRows = 8
	diskPicW    = 100.0
	diskPicH    = 130.0
)

// diskPicCols — ширина картинки диска в знаках.
func (m model) diskPicCols() int {
	return int(math.Ceil(diskPicW / diskPicH * float64(diskPicRows*m.ch) / float64(m.cw)))
}

// diskCell — ширина ячейки картинки в знаках (с воздухом).
func (m model) diskCell() int { return m.diskPicCols() + 2*lockPad }

// diskPicFits — ячейка картинки помещается справа в части шириной w.
func (m model) diskPicFits(w int) bool {
	f := &m.space
	return m.cw > 0 && m.ch > 0 && len(f.disks) > 0 && w-m.diskCell()-1 >= leftMinW
}

// picDisk — диск, который показывает картинка: тот, где курсор.
func (m model) picDisk() (int, int) {
	f := &m.space
	rows := f.rows()
	if len(rows) == 0 {
		return 0, -1
	}
	r := rows[min(f.row, len(rows)-1)]
	return r.disk, r.seg
}

// cellLook — кусок на картинке: доля диска, цвет, как рисовать.
type cellLook struct {
	frac  float64
	c     color.Color
	fill  bool // залить (раздел)
	dash  bool // контур пунктиром (свободно)
	cross bool // × внутри (к удалению)
	cur   bool // под курсором
}

// diskCells — куски диска di по порядку.
func (m model) diskCells(di, cursor int) []cellLook {
	st, f := m.st, &m.space
	d := f.disks[di]
	var out []cellLook
	for i, s := range d.segs {
		c := cellLook{frac: float64(s.size()) / float64(d.size), cur: i == cursor && m.inside, fill: true}
		switch f.segState(di, i) {
		case stLinux:
			c.c = st.Active
		case stDeleted:
			c.c, c.fill, c.cross = st.Color(theme.Off), false, true
		case stBusy:
			c.c = st.BusyDeep
		case stFree:
			c.c, c.fill, c.dash = st.Color(theme.Paused), false, true
		default:
			c.c = st.Color(theme.Busy)
		}
		out = append(out, c)
	}
	return out
}

// diskSpec — картинка диска под курсором для терминала.
func (m model) diskSpec() theme.PicSpec {
	st, cw, ch, cols := m.st, m.cw, m.ch, m.diskPicCols()
	di, seg := m.picDisk()
	kind := m.space.kindOf(di)
	cells := m.diskCells(di, seg)
	key := fmt.Sprintf("%dx%d@%dx%d %d %v %v %v", cols, diskPicRows, cw, ch, kind, cells, st.Bg, st.Active)
	return theme.PicSpec{Key: key, Cols: cols, Rows: diskPicRows, Draw: func() []byte {
		var b bytes.Buffer
		png.Encode(&b, drawDisk(st, cols*cw, diskPicRows*ch, lineWidth(ch), kind, cells).Image())
		return b.Bytes()
	}}
}

// diskPicLines — ячейка картинки шириной cell: картинка, пустая строка,
// тип и размер диска.
func (m model) diskPicLines(cell int) []string {
	cols := m.diskPicCols()
	id := m.diskPics.View(m.diskSpec().Key)
	var out []string
	for r := range diskPicRows {
		if id == 0 {
			out = append(out, "")
		} else {
			out = append(out, strings.Repeat(" ", lockPad)+theme.PlaceholderRow(id, r, cols))
		}
	}
	di, _ := m.picDisk()
	d := m.space.disks[di]
	return append(out, "", lipgloss.PlaceHorizontal(cell, lipgloss.Center,
		m.st.Header.Render(kindNames[m.space.kindOf(di)]+" · "+humanSize(d.size))))
}

// cellSpans — где куски по длине 0..1: по размеру, но не меньше minF.
func cellSpans(cells []cellLook, minF float64) [][2]float64 {
	sizes := make([]float64, len(cells))
	total := 0.0
	for i, c := range cells {
		sizes[i] = max(c.frac, minF)
		total += sizes[i]
	}
	var out [][2]float64
	pos := 0.0
	for _, s := range sizes {
		out = append(out, [2]float64{pos / total, (pos + s) / total})
		pos += s
	}
	return out
}

// drawDisk рисует диск вида kind в картинку w×h пикселей линиями толщиной
// t пикселей.
func drawDisk(st theme.Styles, w, h int, t float64, kind diskKind, cells []cellLook) *theme.Picture {
	p := theme.NewPicture(w, h)
	k := min(float64(w)/diskPicW, float64(h)/diskPicH)
	ox, oy := math.Round((float64(w)-diskPicW*k)/2), math.Round((float64(h)-diskPicH*k)/2)
	if kind == kindNVMe { // планка шириной 50 — по центру поля
		ox += math.Round(25 * k)
	}
	x := func(v float64) float64 { return ox + math.Round(v*k) }
	y := func(v float64) float64 { return oy + math.Round(v*k) }
	green := st.Active
	box := func(x0, y0, x1, y1 float64, c color.Color) {
		fillRect(p, x0, y0, x1, y0+t, c)
		fillRect(p, x0, y1-t, x1, y1, c)
		fillRect(p, x0, y0, x0+t, y1, c)
		fillRect(p, x1-t, y0, x1, y1, c)
	}
	ring := func(cx, cy, r float64, c color.Color) { p.Ring(cx, cy, r-t/2, t, c) }
	disc := func(cx, cy, r float64, c color.Color) {
		p.Fill(cx-r-1, cy-r-1, cx+r+1, cy+r+1, c, func(px, py float64) float64 {
			return min(max(r-math.Hypot(px-cx, py-cy)+0.5, 0), 1)
		})
	}
	cov := func(v float64) float64 { return min(max(v+0.5, 0), 1) }
	gap := max(1, math.Round(k*1.6))   // между кусками
	inset := max(1, math.Round(k*0.9)) // от контура куска до заливки
	dashOn, dashOff := max(2, math.Round(1.6*k)), max(2, math.Round(2.2*k))

	// piece — кусок: dist(px, py) — сколько пикселей от точки до края
	// куска внутрь (меньше нуля — снаружи), along — место точки вдоль
	// ближнего края (для пунктира), hole — тёмные черты блоков в заливке.
	piece := func(c cellLook, x0, y0, x1, y1 float64,
		dist func(px, py float64) float64, along func(px, py float64) float64, hole func(px, py float64) bool) {
		p.Fill(x0-1, y0-1, x1+1, y1+1, c.c, func(px, py float64) float64 {
			v := dist(px, py)
			a := cov(v) * cov(t-v)
			if a > 0 && c.dash && math.Mod(along(px, py), dashOn+dashOff) >= dashOn {
				return 0
			}
			return a
		})
		alpha := 0.0
		switch {
		case c.cur && c.fill:
			alpha = 0.9
		case c.cur:
			alpha = 0.3
		case c.fill:
			alpha = 0.5
		}
		if alpha == 0 {
			return
		}
		fill := theme.Mix(st.Bg, c.c, alpha)
		p.Fill(x0-1, y0-1, x1+1, y1+1, fill, func(px, py float64) float64 {
			if hole != nil && hole(px, py) {
				return 0
			}
			return cov(dist(px, py) - t - inset)
		})
	}

	// bars — куски полосами сверху вниз в x0..x1, y0..y1 (пиксели), не
	// тоньше 3 единиц поля; у залитых — блоки через каждые 5 единиц.
	bars := func(x0, y0, x1, y1 float64) {
		minF := 3 * k / (y1 - y0)
		step := 5 * k
		for i, s := range cellSpans(cells, minF) {
			a := math.Round(y0 + s[0]*(y1-y0))
			b := math.Round(y0+s[1]*(y1-y0)) - gap
			if i == len(cells)-1 {
				b += gap
			}
			b = max(b, a+2*t+1)
			c := cells[i]
			dist := func(px, py float64) float64 { return min(px-x0, x1-px, py-a, b-py) }
			along := func(px, py float64) float64 {
				if min(px-x0, x1-px) < min(py-a, b-py) {
					return py - a
				}
				return px - x0
			}
			hole := func(px, py float64) bool {
				return math.Mod(px-x0, step) < t
			}
			piece(c, x0, a, x1, b, dist, along, hole)
			if c.cross {
				in := t + inset
				p.Line(x0+in, a+in, x1-in, b-in, t, 0, c.c)
				p.Line(x0+in, b-in, x1-in, a+in, t, 0, c.c)
			}
		}
	}

	switch kind {
	case kindNVMe:
		// Плата M.2: полукруглый вырез под винт сверху, контакты снизу с
		// ключом.
		x0, x1, top, bot := x(3), x(47), y(5), y(126)
		fillRect(p, x0, top, x(19.5), top+t, green)
		fillRect(p, x(30.5), top, x1, top+t, green)
		cx, r := x(25), math.Round(5.5*k)
		p.Fill(cx-r-t, top, cx+r+t, top+r+t, green, func(px, py float64) float64 {
			return theme.Edge(math.Abs(math.Hypot(px-cx, py-top)-(r-t/2)), t/2)
		})
		fillRect(p, x0, top, x0+t, bot, green)
		fillRect(p, x1-t, top, x1, y(126), green)
		fillRect(p, x0, bot-t, x(30.5), bot, green) // низ до ключа
		fillRect(p, x(34.5), bot-t, x1, bot, green) // низ после ключа
		fillRect(p, x(30.5), y(119), x(30.5)+t, bot, green)
		fillRect(p, x(34.5)-t, y(119), x(34.5), bot, green)
		fillRect(p, x(30.5), y(119), x(34.5), y(119)+t, green)
		fillRect(p, x0, y(117), x1, y(117)+t, theme.Mix(st.Bg, green, 0.6))
		cw := max(t, math.Round(1.6*k))
		for _, v := range []float64{6.5, 9.6, 12.7, 15.8, 18.9, 22, 25.1, 28.2, 37.5, 40.6, 43.7} {
			fillRect(p, x(v)-cw/2, y(120.5), x(v)+cw/2, y(124), green)
		}
		box(x(8), y(14), x(42), y(113), green)
		bars(x(11.5), y(17.5), x(38.5), y(109.5))
	case kindHDD:
		box(x(3), y(3), x(97), y(127), green)
		for _, s := range [][2]float64{{8.5, 8.5}, {91.5, 8.5}, {8.5, 121.5}, {91.5, 121.5}} {
			ring(x(s[0]), y(s[1]), max(2*t, math.Round(1.5*k)), green)
		}
		cx, cy := x(48), y(48)
		ring(cx, cy, math.Round(40*k), green)
		// Сектора: куски поперёк дорожек, от верха по часовой стрелке, не
		// уже 7°.
		ro, ri := math.Round(36.4*k), math.Round(13.8*k)
		for i, s := range cellSpans(cells, 7.0/360) {
			a0, a1 := s[0]*2*math.Pi, s[1]*2*math.Pi
			c := cells[i]
			angle := func(px, py float64) float64 {
				return math.Mod(math.Atan2(px-cx, -(py-cy))+2*math.Pi, 2*math.Pi) // 0 — вверх
			}
			dist := func(px, py float64) float64 {
				d, ang := math.Hypot(px-cx, py-cy), angle(px, py)
				if ang < a0 || ang > a1 {
					return -1
				}
				side := min(ang-a0, a1-ang) * d
				if len(cells) > 1 {
					side -= gap / 2
				}
				return min(ro-d, d-ri, side)
			}
			along := func(px, py float64) float64 {
				d, ang := math.Hypot(px-cx, py-cy), angle(px, py)
				if min(ro-d, d-ri) < min(ang-a0, a1-ang)*d {
					return ang * d
				}
				return d
			}
			piece(c, cx-ro, cy-ro, cx+ro, cy+ro, dist, along, nil)
			if c.cross {
				pt := func(r, a float64) (float64, float64) { return cx + r*math.Sin(a), cy - r*math.Cos(a) }
				in := t + inset
				da0, da1 := a0+(gap/2+in)/ro, a1-(gap/2+in)/ro
				if len(cells) == 1 {
					da0, da1 = a0+math.Pi/8, a1-math.Pi/8
				}
				ax, ay := pt(ri+in, da0)
				bx, by := pt(ro-in, da1)
				p.Line(ax, ay, bx, by, t, 0, c.c)
				ax, ay = pt(ri+in, da1)
				bx, by = pt(ro-in, da0)
				p.Line(ax, ay, bx, by, t, 0, c.c)
			}
		}
		ring(cx, cy, math.Round(9.4*k), green)
		disc(cx, cy, max(t, 2.6*k), green)
		// Головка в покое: рычаг от оси справа внизу, наконечник у края.
		pts := [][2]float64{{87.53, 101.77}, {92.54, 53.92}, {89.58, 53.42}, {78.47, 100.23}}
		for i, a := range pts {
			b := pts[(i+1)%len(pts)]
			p.Line(x(a[0]), y(a[1]), x(b[0]), y(b[1]), t, t/2, green)
		}
		fillRect(p, x(88.4), y(49.1), x(94.1), y(55.6), green)
		px, py := x(83), y(101)
		disc(px, py, math.Round(6.2*k), st.Bg)
		ring(px, py, math.Round(6.2*k), green)
		disc(px, py, max(t, 2.2*k), green)
	default:
		// 2,5" SSD: коробка, внутри рамка с полосами, снизу два разъёма
		// SATA с контактами.
		box(x(3), y(3), x(97), y(115), green)
		box(x(11), y(11), x(89), y(107), green)
		for _, c := range []struct {
			x0, x1 float64
			pins   int
		}{{12, 34, 7}, {40, 88, 15}} {
			box(x(c.x0), y(115)-t, x(c.x1), y(123), green)
			step := (c.x1 - c.x0) / float64(c.pins+1)
			for i := 1; i <= c.pins; i++ {
				v := x(c.x0 + float64(i)*step)
				fillRect(p, v, y(118), v+t, y(120), green)
			}
		}
		bars(x(15), y(15), x(85), y(103))
	}
	return p
}
