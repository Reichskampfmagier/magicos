package wl

import (
	"encoding/binary"
	"math"
	"testing"
)

// Тёплый белый: красный — полный, синий гаснет быстрее зелёного, и чем
// теплее, тем меньше синего. У 6500K — чистый белый, рядом — почти он.
func TestWhitepoint(t *testing.T) {
	if r, g, b := Whitepoint(6500); r != 1 || g != 1 || b != 1 {
		t.Fatalf("6500K = %v %v %v", r, g, b)
	}
	prevB := 0.0
	for temp := 1000; temp <= 6400; temp += 100 {
		r, g, b := Whitepoint(temp)
		if math.Abs(r-1) > 1e-9 || g >= 1 || b > g || b < prevB-1e-9 {
			t.Fatalf("%dK = %.3f %.3f %.3f (prev blue %.3f)", temp, r, g, b, prevB)
		}
		prevB = b
	}
	if _, g, b := Whitepoint(6400); g < 0.97 || b < 0.93 {
		t.Fatalf("6400K is far from white: %.3f %.3f", g, b)
	}
}

// Таблица: по size значений на цвет, от нуля до доли цвета.
func TestGammaTable(t *testing.T) {
	tb := gammaTable(256, 1, 0.5, 0.25)
	if len(tb) != 256*3*2 {
		t.Fatalf("len = %d", len(tb))
	}
	at := func(color, i int) uint16 { return binary.LittleEndian.Uint16(tb[(color*256+i)*2:]) }
	if at(0, 0) != 0 || at(0, 255) != math.MaxUint16 || at(1, 255) != math.MaxUint16/2 || at(2, 255) != math.MaxUint16/4 {
		t.Fatalf("ends: %d %d %d %d", at(0, 0), at(0, 255), at(1, 255), at(2, 255))
	}
}
