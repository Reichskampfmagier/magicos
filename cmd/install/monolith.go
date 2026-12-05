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

// Монолит — картинка справа от списка в шаге layout, по макету «монолит —
// иконка»: пятигранная призма, гранью к зрителю, из срезов снизу вверх:
//   - / — залит, с блоками (тёмные черты через равный шаг);
//   - /home — просто залит: самый обычный раздел;
//   - swap — косая штриховка: это память, а не файлы;
//   - free — оранжевый пунктир без заливки, всегда сверху;
//   - сверху — крышка: верхняя грань и пустой срез.
//
// Высота среза — по размеру, но не меньше 3 % (маленький swap виден);
// строк с размером 0 нет. У btrfs / и /home — одна часть: у подтомов нет
// своего размера. Срез строки под курсором залит ярче. При шифровании
// вокруг всего, что в LUKS (кроме free), — оболочка. Всё зелёное, кроме
// free. Под картинкой — «ext4 · luks · 249G».
//
// Поле координат — 50×130, как в макете. Срез на уровне L — его видимая
// половина: (5, L−2.27) → (12.64, L+5.95) → (37.36, L+5.95) → (45, L−2.27).

const (
	monoID   = 0x10D000 // много номеров: картинка меняется с размерами
	monoRows = 8
	monoW    = 50.0
	monoH    = 130.0

	monoBottom = 120.0 // нижний срез начинается здесь
	monoTop    = 17.5  // верхний кончается здесь (выше — крышка)
	monoGap    = 2.0
	monoMinF   = 0.03

	monoSide  = 8.22 // насколько боковое ребро среза выше переднего
	monoFront = 5.95 // переднее ребро — ниже уровня L
)

// monoSlice — срез монолита: строка и уровни верха и низа.
type monoSlice struct {
	part   part
	lt, lb float64
}

// monoSlices — срезы снизу вверх: /, /home, swap, free (без пустых).
func (f *layoutForm) monoSlices() []monoSlice {
	var parts []part
	total := 0.0
	for i := range nParts {
		if f.size[i] > 0 {
			parts = append(parts, i)
			total += float64(f.size[i])
		}
	}
	if len(parts) == 0 {
		return nil
	}
	cells := make([]cellLook, len(parts))
	for j, i := range parts {
		cells[j].frac = float64(f.size[i]) / total
	}
	avail := monoBottom - monoTop - monoGap*float64(len(parts)-1)
	var out []monoSlice
	l := monoBottom
	for j, s := range cellSpans(cells, monoMinF) {
		h := (s[1] - s[0]) * avail
		out = append(out, monoSlice{part: parts[j], lt: l - h, lb: l})
		l -= h + monoGap
	}
	return out
}

// monoCols — ширина картинки в знаках.
func (m model) monoCols() int {
	return int(math.Ceil(monoW / monoH * float64(monoRows*m.ch) / float64(m.cw)))
}

// monoCell — ширина ячейки картинки в знаках (с воздухом): не уже
// подписи.
func (m model) monoCell() int {
	return max(m.monoCols()+2*lockPad, lipgloss.Width(m.monoCaption())+2)
}

// monoMinW — список слева от монолита не уже: строки пароля длинные.
const monoMinW = 52

// monoFits — ячейка монолита помещается справа в части шириной w.
func (m model) monoFits(w int) bool {
	return m.cw > 0 && m.ch > 0 && w-m.monoCell()-1 >= monoMinW
}

// monoCaption — подпись под монолитом: ext4 · luks · 249G.
func (m model) monoCaption() string {
	f := &m.layout
	s := fsNames[f.fs]
	if f.crypt {
		s += " · luks"
	}
	return s + " · " + sizeText(f.total)
}

// monoCur — срез под курсором; -1 — курсор не на размерах.
func (m model) monoCur() part {
	f := &m.layout
	if !m.inside || f.row >= int(nParts) || f.fsMenu || f.menu {
		return -1
	}
	return part(f.row)
}

// monoSpec — монолит для терминала сейчас. В ключе — уровни в пикселях:
// размер на 1G, который не сдвигает ни одного пикселя, — та же картинка.
func (m model) monoSpec() theme.PicSpec {
	st, cw, ch, cols, f := m.st, m.cw, m.ch, m.monoCols(), &m.layout
	slices := f.monoSlices()
	cur, crypt := m.monoCur(), f.crypt
	k := min(float64(cols*cw)/monoW, float64(monoRows*ch)/monoH)
	var lv []string
	for _, s := range slices {
		lv = append(lv, fmt.Sprintf("%d:%.0f-%.0f", s.part, s.lt*k, s.lb*k))
	}
	key := fmt.Sprintf("%dx%d@%dx%d %v %d %v %v %v", cols, monoRows, cw, ch, lv, cur, crypt, st.Bg, st.Active)
	return theme.PicSpec{Key: key, Cols: cols, Rows: monoRows, Draw: func() []byte {
		var b bytes.Buffer
		png.Encode(&b, drawMonolith(st, cols*cw, monoRows*ch, lineWidth(ch), slices, cur, crypt).Image())
		return b.Bytes()
	}}
}

// monoLines — ячейка монолита шириной cell: картинка, пустая строка,
// подпись.
func (m model) monoLines(cell int) []string {
	cols := m.monoCols()
	id := m.monoPics.View(m.monoSpec().Key)
	pad := strings.Repeat(" ", (cell-cols)/2)
	var out []string
	for r := range monoRows {
		if id == 0 {
			out = append(out, "")
		} else {
			out = append(out, pad+theme.PlaceholderRow(id, r, cols))
		}
	}
	return append(out, "", lipgloss.PlaceHorizontal(cell, lipgloss.Center, m.st.Header.Render(m.monoCaption())))
}

// drawMonolith рисует монолит в картинку w×h пикселей линиями толщиной t.
func drawMonolith(st theme.Styles, w, h int, t float64, slices []monoSlice, cur part, crypt bool) *theme.Picture {
	p := theme.NewPicture(w, h)
	k := min(float64(w)/monoW, float64(h)/monoH)
	ox, oy := math.Round((float64(w)-monoW*k)/2), math.Round((float64(h)-monoH*k)/2)
	half := math.Mod(t, 2) / 2 // нечётная линия — по середине пикселя
	x := func(u float64) float64 { return ox + math.Round(u*k) + half }
	y := func(v float64) float64 { return oy + math.Round(v*k) + half }
	green, orange := st.Active, st.Color(theme.Paused)
	cov := func(v float64) float64 { return min(max(v+0.5, 0), 1) }

	x5, x12, x37, x45 := x(5), x(12.64), x(37.36), x(45)
	// front и side — переднее и боковое ребро среза на уровне L.
	front := func(l float64) float64 { return y(l + monoFront) }
	side := func(l float64) float64 { return front(l) - monoSide*k }
	// edge — верх среза на уровне l в столбце px.
	edge := func(l, px float64) float64 {
		f, s := front(l), side(l)
		switch {
		case px <= x12:
			return s + (px-x5)/(x12-x5)*(f-s)
		case px >= x37:
			return s + (x45-px)/(x45-x37)*(f-s)
		}
		return f
	}
	// rim — видимое ребро среза на уровне l.
	rim := func(l float64) [][2]float64 {
		return [][2]float64{{x5, side(l)}, {x12, front(l)}, {x37, front(l)}, {x45, side(l)}}
	}
	poly := func(pts [][2]float64, c color.Color) {
		for i := 1; i < len(pts); i++ {
			p.Line(pts[i-1][0], pts[i-1][1], pts[i][0], pts[i][1], t, t/2, c)
		}
	}
	on, off := max(2, math.Round(1.6*k)), max(2, math.Round(1.8*k))
	dashed := func(pts [][2]float64, c color.Color) {
		pos := 0.0 // где в узоре пунктира
		for i := 1; i < len(pts); i++ {
			ax, ay, bx, by := pts[i-1][0], pts[i-1][1], pts[i][0], pts[i][1]
			l := math.Hypot(bx-ax, by-ay)
			for d := 0.0; d < l; {
				ph := math.Mod(pos, on+off)
				step := min(l-d, on+off-ph)
				if ph < on {
					step = min(l-d, on-ph)
					a, b := d/l, (d+step)/l
					p.Line(ax+(bx-ax)*a, ay+(by-ay)*a, ax+(bx-ax)*b, ay+(by-ay)*b, t, 0, c)
				}
				d += step
				pos += step
			}
		}
	}
	// outline — контур среза lt..lb: два ребра и четыре вертикали.
	outline := func(lt, lb float64, c color.Color, dash bool) {
		draw := poly
		if dash {
			draw = dashed
		}
		draw(rim(lt), c)
		draw(rim(lb), c)
		for _, px := range []float64{x5, x12, x37, x45} {
			draw([][2]float64{{px, edge(lt, px)}, {px, edge(lb, px)}}, c)
		}
	}
	inside := func(lt, lb, px, py float64) float64 {
		return min(px-x5, x45-px, py-edge(lt, px), edge(lb, px)-py)
	}

	// Крышка: верхняя грань и пустой срез под ней.
	const capL = 11.5
	poly([][2]float64{{x5, side(capL)}, {x(25), side(capL) - 5.09*k}, {x45, side(capL)}}, green)
	outline(capL, capL+4, green, false)

	encTop := -1.0 // верх зашифрованного: всё, кроме free
	for _, s := range slices {
		isCur := s.part == cur
		switch s.part {
		case partFree:
			if isCur {
				p.Fill(x5-1, edge(s.lt, x5)-1, x45+1, front(s.lb)+1, orange, func(px, py float64) float64 {
					return 0.3 * cov(inside(s.lt, s.lb, px, py))
				})
			}
			outline(s.lt, s.lb, orange, true)
			continue
		case partSwap:
			a := 0.55
			if isCur {
				a = 0.95
			}
			// Штриховка 45°: линии x+y = const через 2.6 поперёк.
			step := 2.6 * math.Sqrt2
			p.Fill(x5-1, edge(s.lt, x5)-1, x45+1, front(s.lb)+1, green, func(px, py float64) float64 {
				sum := ((px-ox)+(py-oy))/k - 23.73
				d := math.Abs(sum-math.Round(sum/step)*step) * k / math.Sqrt2
				return a * theme.Edge(d, t/2) * cov(inside(s.lt, s.lb, px, py))
			})
		default:
			a := 0.34
			if isCur {
				a = 0.72
			}
			// Заливка; у / — с блоками: черты цвета фона через 5.
			blocks := s.part == partRoot
			p.Fill(x5-1, edge(s.lt, x5)-1, x45+1, front(s.lb)+1, green, func(px, py float64) float64 {
				u := (px - ox) / k
				if n := math.Round(u/5) * 5; blocks && n > 5 && n < 45 && math.Abs(px-x(n)) < max(t, 1)/2+0.01 {
					return 0
				}
				return a * cov(inside(s.lt, s.lb, px, py))
			})
		}
		outline(s.lt, s.lb, green, false)
		if encTop < 0 || s.lt < encTop {
			encTop = s.lt
		}
	}

	// Оболочка шифрования: на 2.3 наружу вокруг зашифрованных срезов.
	if crypt && encTop >= 0 {
		lt, lb := encTop, monoBottom
		pt := func(u, v float64) [2]float64 { return [2]float64{x(u), y(v)} }
		poly([][2]float64{
			pt(2.7, lt-8.13), pt(13.64, lt+3.65), pt(36.36, lt+3.65), pt(47.3, lt-8.13),
			pt(47.3, lb-1.37), pt(38.36, lb+8.25), pt(11.64, lb+8.25), pt(2.7, lb-1.37), pt(2.7, lt-8.13),
		}, green)
	}
	return p
}
