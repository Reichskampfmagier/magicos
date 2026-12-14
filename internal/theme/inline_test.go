package theme

import "testing"

// Окно стоит там, где начато, пока кадр влезает; длинный кадр поднимает
// его, короткий потом не опускает.
func TestInlineFrame(t *testing.T) {
	f := NewInlineFrame(30, 40)
	f.Drawn(5)
	if r, ok := f.Row(31); !ok || r != 1 {
		t.Fatalf("Row(31) = %d %v", r, ok)
	}
	f.Drawn(20) // 30+20 > 40 — окно поднялось на 20-ю строку
	if r, _ := f.Row(20); r != 0 {
		t.Fatalf("after scroll Row(20) = %d", r)
	}
	f.Drawn(5)
	if r, _ := f.Row(20); r != 0 {
		t.Fatal("short frame moved the window down")
	}
	if _, ok := f.Row(10); ok {
		t.Fatal("row above window")
	}
	f.Drawn(100) // выше терминала — с первой строки
	if r, _ := f.Row(0); r != 0 {
		t.Fatal("oversized frame not at top")
	}
	var nf *InlineFrame
	if _, ok := nf.Row(0); ok {
		t.Fatal("nil frame knows rows")
	}
}
