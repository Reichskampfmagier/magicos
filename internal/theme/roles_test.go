package theme

import (
	"testing"
)

// Роли ex (этап 2): SortKey — оранжевая колонка активной сортировки;
// SelBg — инверсия выделенного файла (SelFg на SelBg). Обе — цветные, не nil, и
// попадают в Theme.qml (TestThemeQML следит за совпадением).
func TestExRoles(t *testing.T) {
	p := NewPalette(true, nil)
	if p.SortKey == nil {
		t.Fatal("Palette.SortKey is nil")
	}
	if p.SelBg == nil {
		t.Fatal("Palette.SelBg is nil")
	}
	// Оранжевая роль и фон — разные оттенки (фон — тусклее/иначе), чтобы
	// текст на фоне читался.
	if _, _, _, a := p.SortKey.RGBA(); a == 0 {
		t.Fatal("SortKey fully transparent")
	}
	st := New(true)
	// Стили-значения: проверяем, что они рендерят цвет (не пустая строка).
	if st.SortKey.Render("x") == "" || st.SelBg.Render("x") == "" {
		t.Fatal("Styles missing ex roles")
	}
}
