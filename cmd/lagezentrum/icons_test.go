package main

import (
	"bytes"
	"image/png"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"magicos/internal/theme"
)

// Значки разбираются, и на строке любой высоты каждый виден целиком.
func TestIcons(t *testing.T) {
	st := sized(settings{}, 80, 14).st
	for _, ft := range fileTypes {
		for _, c := range [][2]int{{8, 17}, {10, 20}, {10, 24}, {20, 41}} {
			img, err := png.Decode(bytes.NewReader(theme.IconMark(c[0], c[1], st.Gray[3], icons[ft.mark])))
			if err != nil {
				t.Fatal(err)
			}
			n := 0
			b := img.Bounds()
			for y := range b.Dy() {
				for x := range b.Dx() {
					if _, _, _, a := img.At(x, y).RGBA(); a > 0 {
						n++
						if y == 0 || y == b.Dy()-1 || x == b.Dx()-1 {
							t.Fatalf("%s %v: обрезан в %d,%d", ft.name, c, x, y)
						}
					}
				}
			}
			if n < c[0]*2 {
				t.Errorf("%s %v: пусто", ft.name, c)
			}
		}
	}
	for _, bad := range []string{"", `<svg viewBox="0 0 20 20" stroke-width="1"></svg>`, `<svg viewBox="0 0 20 20" stroke-width="1"><path d="M1 1 A3 3"/></svg>`} {
		if _, err := parseIcon([]byte(bad)); err == nil {
			t.Errorf("годится: %q", bad)
		}
	}
}

// Меню создаёт каждый тип: буквой, с его окончанием; файл — обычный,
// открывается в редакторе. Буквы не повторяются.
func TestCreateTypes(t *testing.T) {
	b := treeBase(t)
	m := treeModel(t, b)
	seen := map[string]bool{}
	for _, it := range createItems {
		if seen[it.letter] {
			t.Errorf("буква %q дважды", it.letter)
		}
		seen[it.letter] = true
	}
	for _, ft := range fileTypes {
		m.focus = focusTree
		m = dkeys(t, at(t, m, "а.md"), ctrlA, tea.KeyPressMsg{Code: rune(ft.letter[0]), Text: ft.letter})
		if m.tree.field == nil || !strings.Contains(strings.Join(treeText(m), "\n"), "┌─ "+ft.name+" ─") {
			t.Fatalf("%s: нет поля", ft.name)
		}
		m = dkeys(t, dkeys(t, m, txt("новый "+ft.name)...), enterKey)
		p := "новый " + ft.name + ft.ext
		if m.err != "" || !has(t, filepath.Join(b, p)) || m.tree.cur != p {
			t.Fatalf("%s: %q, курсор %q", ft.name, m.err, m.tree.cur)
		}
		r := m.tree.rows[m.tree.index()]
		if r.e.kind != ft.kind || !r.e.opens() {
			t.Errorf("%s: %+v", ft.name, r.e)
		}
	}
}
