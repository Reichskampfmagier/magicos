package main

import (
	"image/color"
	"testing"

	"magicos/internal/logo"
)

// logo.svg разбирается целиком: три контура, прорези маски.
func TestLogoParse(t *testing.T) {
	if parseErr != nil {
		t.Fatal(parseErr)
	}
	if len(parsedLogo.paths) != 3 || len(parsedLogo.cuts) < 30 {
		t.Errorf("контуров %d, прорезей %d", len(parsedLogo.paths), len(parsedLogo.cuts))
	}
	if _, err := parsePath("M0 0 l1 1", &svgLogo{}); err == nil {
		t.Error("относительная команда принята")
	}
}

// Логотип — той же ширины, что логотип MagicOS на экране входа; не влезает
// по высоте — меньше. Картинка — с буквами и с прорезями.
func TestLogoBox(t *testing.T) {
	want, _, _ := logo.Box(10, 20, 196, 1<<30)
	cols, rows, ok := logoBox(10, 20, 200, 50)
	if !ok || cols != want {
		t.Fatalf("ширина %d, want %d", cols, want)
	}
	small, low, ok := logoBox(10, 20, 200, 3)
	if !ok || low != 3 || small >= cols {
		t.Errorf("не влезает: %d×%d", small, low)
	}
	if _, _, ok := logoBox(0, 0, 200, 50); ok {
		t.Error("картинка без размера знака")
	}
	img := drawLogo(color.White, cols*10, rows*20)
	inked, rowsInk := 0, 0
	for y := range img.Bounds().Dy() {
		n := 0
		for x := range img.Bounds().Dx() {
			if img.NRGBAAt(x, y).A > 128 {
				n++
			}
		}
		inked += n
		if n > 0 {
			rowsInk++
		}
	}
	if inked == 0 || rowsInk == img.Bounds().Dy() {
		t.Errorf("закрашено %d, рядов с краской %d из %d", inked, rowsInk, img.Bounds().Dy())
	}
}

// Картинка логотипа уходит в терминал только после того, как известен
// цвет фона: раньше программа ещё не на полноэкранном экране, и у kitty
// картинка оказалась бы не на том экране.
func TestLogoWaitsForBackground(t *testing.T) {
	fresh(t)
	m := setupModel(t, settings{})
	m.cw, m.ch = 10, 20
	if m.syncLogo() != nil {
		t.Fatal("логотип ушёл до цвета фона")
	}
	if _, cmd := m.Update(bgTimeoutMsg{}); cmd == nil {
		t.Error("логотип не уходит и после ожидания фона")
	}
}
