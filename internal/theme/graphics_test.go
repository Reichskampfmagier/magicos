package theme

import (
	"bytes"
	"fmt"
	stdimage "image"
	"image/png"
	"math/rand/v2"
	"testing"
)

// Кадр карты размером с экран ноутбука: почти пустой (сетка) и пёстрый
// (как спутниковый снимок — PNG его почти не сжимает).
func benchFrame(noisy bool) *stdimage.NRGBA {
	img := stdimage.NewNRGBA(stdimage.Rect(0, 0, 1920, 1080))
	r := rand.New(rand.NewPCG(1, 2))
	for i := 0; i < len(img.Pix); i += 4 {
		x, y := (i/4)%1920, (i/4)/1920
		switch {
		case noisy:
			v := uint8(x/3 + y/5 + r.IntN(40))
			img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = v, v/2+40, 255-v, 255
		case x%100 == 0 || y%100 == 0:
			img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = 90, 90, 90, 255
		}
	}
	return img
}

// Через поток: PNG и base64 (ImageVirtual).
func benchStream(b *testing.B, noisy bool) {
	img := benchFrame(noisy)
	b.ResetTimer()
	for b.Loop() {
		var buf bytes.Buffer
		png.Encode(&buf, img)
		s := ImageVirtual(1, 192, 49, buf.Bytes())
		b.ReportMetric(float64(len(s))/1e6, "MB-sent")
	}
}

// Через общую память: сырые пиксели (ImageVirtualShm).
func benchShm(b *testing.B, noisy bool) {
	img := benchFrame(noisy)
	b.ResetTimer()
	id := uint32(0)
	for b.Loop() {
		id++
		s, err := ImageVirtualShm(id, 192, 49, img)
		if err != nil {
			b.Fatal(err)
		}
		b.ReportMetric(float64(len(s))/1e6, "MB-sent")
		RemoveShm(ShmName(fmt.Sprintf("img%d", id)))
	}
}

func BenchmarkFrameStreamGrid(b *testing.B)  { benchStream(b, false) }
func BenchmarkFrameStreamNoisy(b *testing.B) { benchStream(b, true) }
func BenchmarkFrameShmGrid(b *testing.B)     { benchShm(b, false) }
func BenchmarkFrameShmNoisy(b *testing.B)    { benchShm(b, true) }
