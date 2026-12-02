package theme

import (
	"strings"
	"testing"

	"charm.land/lipgloss/v2"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
)

// Заполнитель с диакритиками — одна ячейка и для Lip Gloss, и для x/ansi:
// иначе рамка вокруг картинки съедет.
func TestPlaceholderWidth(t *testing.T) {
	for _, n := range []int{1, 64, PlaceholderMax, PlaceholderMax + 103} {
		row := PlaceholderRow(0x4D0001, 5, n)
		if w := lipgloss.Width(row); w != n {
			t.Errorf("%d cells: lipgloss width %d", n, w)
		}
		if w := ansi.StringWidth(row); w != n {
			t.Errorf("%d cells: ansi width %d", n, w)
		}
	}
	if PlaceholderMax != 297 {
		t.Errorf("diacritics: %d, kitty has 297", PlaceholderMax)
	}
}

// Обрезка строки картинки (рамка, меню поверх) не отрывает диакритики
// от знака и не теряет цвет-номер картинки.
func TestPlaceholderCut(t *testing.T) {
	const n = 40
	row := PlaceholderRow(0x4D0001, 2, n)
	for _, k := range []int{1, 7, 39} {
		left := ansi.Truncate(row, k, "")
		if w := lipgloss.Width(left); w != k {
			t.Errorf("truncate %d: width %d", k, w)
		}
		if got := ansi.Strip(left); got != ansi.Strip(PlaceholderRow(1, 2, k)) {
			t.Errorf("truncate %d: cells changed", k)
		}
		right := ansi.TruncateLeft(row, k, "")
		if w := lipgloss.Width(right); w != n-k {
			t.Errorf("truncate left %d: width %d", k, w)
		}
		if got, want := ansi.Strip(right), ansi.Strip(PlaceholderCells(1, 2, k, n)); got != want {
			t.Errorf("truncate left %d: cells changed", k)
		}
		if !strings.Contains(right, "38;2;77;0;1") {
			t.Errorf("truncate left %d: image colour lost: %q", k, right)
		}
	}
}

// Рисовалка Bubble Tea (ultraviolet) кладёт заполнитель со всеми
// диакритиками в одну клетку экрана.
func TestPlaceholderCells(t *testing.T) {
	n := PlaceholderMax + 3
	buf := uv.NewScreenBuffer(n+5, 1)
	uv.NewStyledString(PlaceholderRow(0x4D0001, 3, n)).Draw(buf, buf.Bounds())
	for x := range n {
		c := buf.CellAt(x, 0)
		r := []rune(c.Content)
		want := 3 // знак, ряд, столбец
		if x >= PlaceholderMax {
			want = 1 // ряд и столбец kitty берёт от соседа слева
		}
		if c.Width != 1 || len(r) != want || r[0] != placeholder {
			t.Fatalf("cell %d: %q width %d", x, c.Content, c.Width)
		}
		if want == 3 && (r[1] != diacritics[3] || r[2] != diacritics[x]) {
			t.Fatalf("cell %d: row/column %U %U", x, r[1], r[2])
		}
	}
}

// Кусок строки за таблицей: у первого знака — ряд (столбец kitty возьмёт
// от соседа слева), дальше — голые знаки.
func TestPlaceholderCellsBeyond(t *testing.T) {
	from := PlaceholderMax + 10
	r := []rune(ansi.Strip(PlaceholderCells(1, 4, from, from+3)))
	want := []rune{placeholder, diacritics[4], placeholder, placeholder}
	if string(r) != string(want) {
		t.Errorf("got %U, want %U", r, want)
	}
}
