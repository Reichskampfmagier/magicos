package main

import (
	"image"
	"path/filepath"
	"testing"

	"magicos/internal/theme"
)

// nonEmptyRows — по каким строкам картинки что-то нарисовано (первая и
// последняя).
func nonEmptyRows(img *image.RGBA) (int, int) {
	first, last := -1, -1
	for y := img.Rect.Min.Y; y < img.Rect.Max.Y; y++ {
		for x := img.Rect.Min.X; x < img.Rect.Max.X; x++ {
			if img.RGBAAt(x, y).A > 0 {
				if first < 0 {
					first = y
				}
				last = y
				break
			}
		}
	}
	return first, last
}

// Картинка: над значком — всё нарисованное выше точки, под — ниже;
// вместо значка — вокруг точки.
func TestPointImagePosition(t *testing.T) {
	dir := t.TempDir()
	pngFile(t, filepath.Join(dir, "p.png"), 20, 20)
	st := theme.New(true)
	file := filepath.Join(dir, "p.png")
	at := [2]float32{100, 100}
	for _, c := range []struct {
		pos        string
		above, low bool // есть ли нарисованное заметно выше / ниже точки
	}{{"top", true, false}, {"bottom", false, true}, {"", false, false}} { // вместо значка — ±14 вокруг
		img := image.NewRGBA(image.Rect(0, 0, 200, 200))
		v := newPointView(st, at, objStyle{ImgPos: c.pos}, "", file, 45, 1, 14)
		v.draw(img, 1, st.Map.DrawEdge, false)
		first, last := nonEmptyRows(img)
		if (first < 100-15) != c.above || (last > 100+15) != c.low {
			t.Errorf("%q: rows %d…%d", c.pos, first, last)
		}
	}
}

// Фиксированный размер: картинка 100 м растёт вдвое с каждым зумом;
// мельче FixedImgMin — не рисуется; обычный размер — от зума не зависит.
func TestFixedSizes(t *testing.T) {
	s := objStyle{ImgSize: 100}
	a, b := imageSide(s, 1, 45, 15), imageSide(s, 1, 45, 16)
	if a == 0 || b < 2*a-8 || b > 2*a+8 {
		t.Errorf("z15 %d z16 %d", a, b)
	}
	if imageSide(s, 1, 45, 3) != 0 {
		t.Error("tiny image drawn")
	}
	if imageSide(objStyle{}, 1, 45, 3) != imageSide(objStyle{}, 1, 45, 17) {
		t.Error("standard size depends on zoom")
	}
	if px := textPx(objStyle{TextSize: 50}, 1, 45, 17); px <= 0 || px > FixedTextMax {
		t.Errorf("text px %v", px)
	}
	if textPx(objStyle{TextSize: 50}, 1, 45, 5) != 0 {
		t.Error("tiny text drawn")
	}
}

// Фиксированный текст — в тайле точек (буквы цвета текста), а не среди
// подписей; обычный — подписью, над точкой — сдвиг вверх.
func TestFixedText(t *testing.T) {
	st := theme.New(true)
	p := lonLat{10, 45}
	objs := []object{{ID: 1, Rev: 1, Kind: kindPoint, Pts: []lonLat{p}, Label: "БАЗА",
		Style: objStyle{TextSize: 200, TextPos: "center", TextColor: "red"}}}
	l := newObjLayer()
	l.sync(objs, nil, "s", "")
	x, y := project(p[1], p[0], 16)
	k := tileKey{16, int(x) / TileSize, int(y) / TileSize}
	if ls := l.labels(st, k, 18); len(ls) != 0 {
		t.Errorf("fixed text among labels: %+v", ls)
	}
	img := l.tile(st, k, 18, true)
	if img == nil {
		t.Fatal("no tile")
	}
	red := drawColor(st.Map, "red")
	rr, _, _, _ := red.RGBA()
	found := false
	for i := 0; i+3 < len(img.Pix); i += 4 {
		if img.Pix[i+3] == 255 && img.Pix[i] == uint8(rr>>8) {
			found = true
			break
		}
	}
	if !found {
		t.Error("no text pixels")
	}
	// Обычный текст над точкой — подпись со сдвигом вверх.
	objs[0].Style, objs[0].Rev = objStyle{TextPos: "top"}, 2
	l.sync(objs, nil, "s", "")
	if ls := l.labels(st, k, 18); len(ls) != 1 || ls[0].mark >= 0 {
		t.Errorf("label above: %+v", ls)
	}
}

// Размер ×N — на экране, от зума не зависит; метры теперь растут дальше
// прежних 384 пикселей.
func TestScreenSizes(t *testing.T) {
	s := objStyle{ImgSize: -4, TextSize: -3}
	if a, b := imageSide(s, 1, 45, 5), imageSide(s, 1, 45, 17); a != b || a < 4*imageSide(objStyle{}, 1, 45, 5)-4 {
		t.Errorf("×4 image: z5 %d z17 %d", a, b)
	}
	if a, b := textPx(s, 1, 45, 5), textPx(s, 1, 45, 17); a != b || a < 3*labelPx(1)-1 {
		t.Errorf("×3 text: z5 %v z17 %v", a, b)
	}
	if px := imageSide(objStyle{ImgSize: 1000}, 1, 45, 17); px <= 384 {
		t.Errorf("1 km at z17: %d px", px)
	}
	if sizeName(-2) != "×2" || sizeName(5000) != "5 km" {
		t.Error(sizeName(-2), sizeName(5000))
	}
}

// Текст и картинка с одной стороны: текст ближе к точке, картинка — за
// ним; с разных — каждый у значка.
func TestPointTextNearer(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "p.png")
	pngFile(t, file, 20, 20)
	st := theme.New(true)
	at := [2]float32{200, 200}
	for _, pos := range []string{"top", "bottom"} {
		s := objStyle{ImgPos: pos, TextPos: pos, TextSize: -2}
		v := newPointView(st, at, s, "БАЗА", file, 45, 1, 14)
		sign := 1.0
		if pos == "top" {
			sign = -1
		}
		text := sign * v.textOff(1)
		img := v.imgStart(1)
		if text <= 0 || img < text+v.textH/2 {
			t.Errorf("%s: text at %v (h %v), image from %v", pos, text, v.textH, img)
		}
		// Картинка нарисована за текстом.
		dst := image.NewRGBA(image.Rect(0, 0, 400, 400))
		v.draw(dst, 1, st.Map.DrawEdge, false)
		first, last := nonEmptyRows(dst)
		if pos == "top" && float64(first) > 200-img-20 || pos == "bottom" && float64(last) < 200+img+20 {
			t.Errorf("%s: rows %d…%d, image from %v", pos, first, last, img)
		}
		// Подпись standard — та же раскладка: картинка за строкой подписи.
		s.TextSize = 0
		v = newPointView(st, at, s, "БАЗА", file, 45, 1, 14)
		if v.textH <= 0 || v.imgStart(1) < v.core(1)+v.textH {
			t.Errorf("%s label: core %v h %v image from %v", pos, v.core(1), v.textH, v.imgStart(1))
		}
	}
	// Текст снизу, картинка сверху — картинка сразу у значка.
	v := newPointView(st, at, objStyle{ImgPos: "top"}, "БАЗА", file, 45, 1, 14)
	if v.imgStart(1) != v.core(1)+pointGap {
		t.Errorf("image apart from text: %v", v.imgStart(1))
	}
}

// Выделенная точка поверх кадра: картинка standard над значком — целиком,
// и с текстом с той же стороны (рамка слоя — с запасом на неё).
func TestSelectedPointImageNotClipped(t *testing.T) {
	dir := t.TempDir()
	pngFile(t, filepath.Join(dir, "p.png"), 20, 20)
	st := theme.New(true)
	v := view{Lat: 0, Lon: 0, Zoom: 10}
	p := lonLat{0, 0}
	for _, pos := range []string{"top", "bottom"} {
		for _, text := range []string{"", pos} {
			img := image.NewNRGBA(image.Rect(0, 0, 300, 300))
			o := object{ID: 1, Kind: kindPoint, Pts: []lonLat{p}, Label: "БАЗА", Image: "p.png",
				Style: objStyle{ImgPos: pos, TextPos: or(text, "center")}}
			drawObjects(img, st, v, 1, drawSnap{objs: []object{o}, sel: 1, imgDir: dir})
			pv := newPointView(st, [2]float32{150, 150}, o.Style, o.Label, filepath.Join(dir, "p.png"), 0, 1, 10)
			far := int(pv.imgStart(1)) + thumbPx(1) // дальний край картинки от точки
			y := 150 + far - 2
			if pos == "top" {
				y = 150 - far + 2
			}
			if c := img.NRGBAAt(150, y); c.A == 0 {
				t.Errorf("image %s, text %q: nothing at far edge y=%d", pos, text, y)
			}
		}
	}
}

// Крупнее, чем в памяти: картинка растёт дальше FixedImgMax (растянутой),
// а в памяти остаётся FixedImgMax.
func TestImageBeyondMemoryCap(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "p.png")
	pngFile(t, file, 20, 20)
	st := theme.New(true)
	s := objStyle{ImgSize: 2000000} // 2000 km
	if a, b := imageSide(s, 1, 45, 7), imageSide(s, 1, 45, 8); a <= FixedImgMax || b < 2*a-8 {
		t.Errorf("z7 %d z8 %d", a, b)
	}
	v := newPointView(st, [2]float32{200, 200}, s, "", file, 45, 1, 8)
	if v.img == nil || v.img.Rect.Dx() != FixedImgMax || v.side <= FixedImgMax {
		t.Fatalf("bitmap %v, side %d", v.img.Rect, v.side)
	}
	dst := image.NewRGBA(image.Rect(0, 0, 400, 400))
	v.draw(dst, 1, st.Map.DrawEdge, false)
	if dst.RGBAAt(10, 10).A == 0 || dst.RGBAAt(10, 390).A == 0 { // левая половина картинки — красная
		t.Error("stretched image not drawn over the whole area")
	}
}
