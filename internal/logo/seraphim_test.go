package logo

import (
	"math"
	"testing"
)

// Серафим — даунскейл: размер картинки ровно cols*cw × rows*ch, холст не пуст.
func TestSeraphim(t *testing.T) {
	sw, sh := SeraphimSize()
	if sw <= 0 || sh <= 0 {
		t.Fatalf("холст %dx%d", sw, sh)
	}
	for _, c := range []struct{ cols, cw, rows, ch int }{
		{19, 10, 7, 20},
		{1, 1, 1, 2},
		{40, 8, 12, 16},
	} {
		img := Seraphim(c.cols, c.cw, c.rows, c.ch)
		b := img.Bounds()
		if b.Dx() != c.cols*c.cw || b.Dy() != c.rows*c.ch {
			t.Errorf("Seraphim(%d,%d,%d,%d): %dx%d", c.cols, c.cw, c.rows, c.ch, b.Dx(), b.Dy())
		}
	}
	// Нулевой блок — не паника, а капля пикселей.
	if b := Seraphim(0, 10, 7, 20).Bounds(); b.Dx() != 1 || b.Dy() != 1 {
		t.Errorf("пустой блок: %v", b)
	}
}

// Фон прозрачный: углы — фон макета, они прозрачны; середина — глаз,
// она непрозрачна; заливка не съела крылья.
func TestSeraphimTransparent(t *testing.T) {
	img := Seraphim(19, 10, 7, 20)
	b := img.Bounds()
	for _, p := range [][2]int{{0, 0}, {b.Dx() - 1, 0}, {0, b.Dy() - 1}, {b.Dx() - 1, b.Dy() - 1}} {
		if _, _, _, a := img.At(p[0], p[1]).RGBA(); a != 0 {
			t.Errorf("угол %v: альфа %x, фон не прозрачен", p, a)
		}
	}
	if _, _, _, a := img.At(b.Dx()/2, b.Dy()/2).RGBA(); a == 0 {
		t.Errorf("середина (глаз): прозрачна")
	}
	var opaque, total int
	for y := 0; y < b.Dy(); y++ {
		for x := 0; x < b.Dx(); x++ {
			total++
			if _, _, _, a := img.At(x, y).RGBA(); a != 0 {
				opaque++
			}
		}
	}
	if opaque*10 < total {
		t.Errorf("заливка съела крылья: непрозрачных %d из %d", opaque, total)
	}
}

// Сер афим не растягивается: аспект блока (cols*cw × rows*ch пикселей)
// близок к аспекту холста.
func TestSeraphimCols(t *testing.T) {
	sw, sh := SeraphimSize()
	cols := SeraphimCols(7, 10, 20)
	if cols <= 0 {
		t.Fatalf("cols %d", cols)
	}
	got := float64(cols*10) / float64(7*20)
	want := float64(sw) / float64(sh)
	if math.Abs(got-want)/want > 0.15 {
		t.Errorf("аспект блока %.2f, холста %.2f", got, want)
	}
}
