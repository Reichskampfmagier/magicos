package main

import (
	"testing"
	"time"
)

// Та же секунда — картинку второй раз не шлём; другая или после того,
// как её убрали, — шлём.
func TestDialCache(t *testing.T) {
	c := &dialCache{}
	at := time.Date(2026, 1, 1, 10, 8, 37, 0, time.UTC)
	d := dialSpec{size: 40, t: at, st: newModel().st}
	if c.fresh(d) == nil {
		t.Fatal("first picture not sent")
	}
	if c.fresh(d) != nil {
		t.Fatal("same picture sent twice")
	}
	d.t = at.Add(time.Second)
	if c.fresh(d) == nil {
		t.Fatal("next second not sent")
	}
	c.gone()
	if c.fresh(d) == nil {
		t.Fatal("not sent again after it was removed")
	}
}

// В 12:00:00 над центром — стрелки, правее центра до цифр — пусто.
func TestDialImage(t *testing.T) {
	img := dialImage(newModel().st, time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC), 176, nil)
	if img.Bounds().Dx() != 176 {
		t.Fatalf("size %v", img.Bounds())
	}
	if img.NRGBAAt(88, 50).A == 0 {
		t.Fatal("no hand above the center")
	}
	if img.NRGBAAt(88+25, 88).A != 0 {
		t.Fatal("something between the center and the numerals")
	}
	if img.NRGBAAt(2, 2).A != 0 {
		t.Fatal("corner is not transparent")
	}
}
