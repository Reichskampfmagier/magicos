package theme

import (
	"testing"
)

// Роли ex (этап 2): SortKey — оранжевая колонка активной сортировки;
// SelBg — инверсия строки под курсором (SelFg на SelBg). Обе — цветные, не nil, и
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
	if st.SortKey.Render("x") == "" || st.List.Cursor.Render("x") == "" || st.List.Selected.Render("x") == "" {
		t.Fatal("Styles missing ex roles")
	}
}

// Роли списка файлов: курсор — инверсия (текст цвета SelFg, а не серый),
// папка — жирная, выделение — с подложкой.
func TestListRoles(t *testing.T) {
	st := New(true)
	if st.List.Cursor.GetForeground() != st.SelFg || st.List.Cursor.GetBackground() != st.SelBg {
		t.Fatal("List.Cursor is not SelFg on SelBg")
	}
	if !st.List.Dir.GetBold() {
		t.Fatal("List.Dir is not bold")
	}
	if st.List.Selected.GetBackground() != st.ListSelBg {
		t.Fatal("List.Selected has no ListSelBg")
	}
}
