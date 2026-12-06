package logo

import (
	"testing"

	"github.com/charmbracelet/x/ansi"

	"magicos/internal/theme"
)

// Логотип знаками — под размер экрана: клетками или словом.
func TestLogoChars(t *testing.T) {
	st := theme.New(true)
	for _, c := range []struct{ w, h, rows int }{{200, 60, Rows}, {30, 60, 1}, {200, 3, 1}} {
		l := Chars(st, c.w, c.h)
		if len(l) != c.rows {
			t.Errorf("%dx%d: %d rows, want %d", c.w, c.h, len(l), c.rows)
		}
		for _, r := range l {
			if w := ansi.StringWidth(r); w > c.w {
				t.Errorf("%dx%d: row %d wide", c.w, c.h, w)
			}
		}
	}
}

// Логотип картинкой: влезает в отведённое место, буквы и тень на месте.
func TestLogoImage(t *testing.T) {
	st := theme.New(true)
	for _, room := range [][2]int{{196, 40}, {76, 8}, {200, 3}} {
		cols, rows, ok := Box(10, 20, room[0], room[1])
		if !ok {
			t.Fatalf("%v: no room for picture", room)
		}
		if cols > room[0] || rows > room[1] {
			t.Errorf("%v: picture %dx%d does not fit", room, cols, rows)
		}
	}
	img := Draw(st, 600, 120)
	ink, shadow := 0, 0
	for i := 0; i < len(img.Pix); i += 4 {
		if img.Pix[i+3] == 255 { // на чёрном фоне подложка (Shade) — тёмная, буквы — яркие
			if bright := max(img.Pix[i], img.Pix[i+1], img.Pix[i+2]); bright < 128 {
				shadow++
			} else {
				ink++
			}
		}
	}
	if ink < 1000 || shadow < 100 {
		t.Errorf("logo: %d ink pixels, %d shadow pixels", ink, shadow)
	}
}
