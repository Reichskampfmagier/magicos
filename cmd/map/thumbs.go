package main

import (
	"errors"
	"image"
	"io"
	"os"
	"sync"

	xdraw "golang.org/x/image/draw"
)

// Миниатюры точек на карте: квадрат фото, обрезанного по центру (рисует
// pointlook.go).
// Миниатюры уменьшаются один раз и держатся в памяти; файл не читается —
// у точки обычный значок.

// Размеры на клетку 18 пикселей.
const (
	ThumbSize = 26.0 // сторона фото
)

// thumbPx — сторона миниатюры в пикселях при масштабе scale (клетка/18).
func thumbPx(scale float64) int { return max(int(ThumbSize*scale), 8) }

// thumbCache — готовые миниатюры: файл и размер → картинка (nil — не
// вышло). Общий для всех тайлов и кадров — под замком.
type thumbCache struct {
	mu    sync.Mutex
	m     map[string]*image.NRGBA
	bytes int // сколько занимают
}

var thumbs = &thumbCache{m: map[string]*image.NRGBA{}}

// ThumbCacheBytes — миниатюры в памяти, не больше, байты (крупная —
// до 16 МБ).
const ThumbCacheBytes = 256 << 20

// get — миниатюра file стороной size; nil — файл не картинка.
func (c *thumbCache) get(file string, size int) *image.NRGBA {
	key := picKey(file, size, size)
	c.mu.Lock()
	img, ok := c.m[key]
	c.mu.Unlock()
	if ok {
		return img
	}
	img, _ = loadSquare(file, size) // ошибка — nil: обычный значок
	n := 64                         // и у пустой — запись в кеше
	if img != nil {
		n += len(img.Pix)
	}
	c.mu.Lock()
	if c.bytes+n > ThumbCacheBytes {
		clear(c.m)
		c.bytes = 0
	}
	c.m[key] = img
	c.bytes += n
	c.mu.Unlock()
	return img
}

// loadSquare — картинка file, обрезанная по центру до квадрата, стороной
// size.
func loadSquare(file string, size int) (*image.NRGBA, error) {
	f, err := os.Open(file)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	src, _, err := image.Decode(io.LimitReader(f, ImageMaxBytes))
	if err != nil {
		return nil, errors.New("not an image")
	}
	b := src.Bounds()
	side := min(b.Dx(), b.Dy())
	min := image.Pt(b.Min.X+(b.Dx()-side)/2, b.Min.Y+(b.Dy()-side)/2)
	crop := image.Rectangle{Min: min, Max: min.Add(image.Pt(side, side))} // не image.Rect: тот переставит углы
	out := image.NewNRGBA(image.Rect(0, 0, size, size))
	xdraw.CatmullRom.Scale(out, out.Rect, src, crop, xdraw.Src, nil)
	return out, nil
}
