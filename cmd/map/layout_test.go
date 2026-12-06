package main

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

func TestLayoutRoom(t *testing.T) {
	all := [nPanels]bool{true, true}
	none := [nPanels]bool{}
	for _, c := range []struct {
		name         string
		w, h         int
		want         [nPanels]bool
		top, objects bool
		mapW, mapH   int
		small        bool
	}{
		{"big monitor", 300, 80, all, true, true, 300 - 2 - ObjectsW - 1, 80 - 3 - TopH - 1, false},
		{"laptop", 120, 35, all, true, true, 120 - 2 - ObjectsW - 1, 35 - 3 - TopH - 1, false},
		{"panels off", 120, 35, none, false, false, 118, 32, false},
		{"low: top goes", 120, 12, all, false, true, 120 - 2 - ObjectsW - 1, 9, false},
		{"narrow: objects go", 70, 35, all, true, false, 68, 35 - 3 - TopH - 1, false},
		{"tiny", MinW - 1, 40, all, false, false, 0, 0, true},
		{"flat", 100, MinH - 1, all, false, false, 0, 0, true},
		{"smallest", MinW, MinH, all, false, false, MinW - 2, MinH - 3, false},
	} {
		l := newLayout(c.w, c.h, c.want)
		if l.small != c.small || l.top != c.top || l.objects != c.objects || l.mapW != c.mapW || l.mapH != c.mapH {
			t.Errorf("%s: got %+v, want small=%v top=%v objects=%v map %d×%d",
				c.name, l, c.small, c.top, c.objects, c.mapW, c.mapH)
		}
	}
}

// Секции верхнего блока заполняют всю ширину; emphasis — ровно над
// objects; в тесноте сначала уходит socket, потом image, потом api.
func TestTopSections(t *testing.T) {
	names := func(l layout) (s []string, w int) {
		for i, sp := range l.sections {
			s = append(s, sectionNames[sp.sec])
			w += sp.w
			if i > 0 {
				w++ // линия между секциями
			}
		}
		return s, w
	}
	all := [nPanels]bool{true, true}
	for _, c := range []struct {
		w    int
		want string
	}{
		{200, "socket api image mode emphasis"},
		{157, "socket api image mode emphasis"},
		{156, "api image mode emphasis"},
		{124, "api image mode emphasis"},
		{123, "api mode emphasis"},
		{92, "api mode emphasis"},
		{91, "mode emphasis"},
		{79, "mode emphasis"},
	} {
		l := newLayout(c.w, 40, all)
		got, width := names(l)
		if strings.Join(got, " ") != c.want || width != c.w-2 {
			t.Errorf("width %d: %v (%d wide), want %s", c.w, got, width, c.want)
		}
		if l.objects && l.sections[len(l.sections)-1].w != ObjectsW {
			t.Errorf("width %d: emphasis not over objects", c.w)
		}
	}
	// Без objects emphasis — последней секцией во всю оставшуюся ширину.
	l := newLayout(200, 40, [nPanels]bool{panelTop: true})
	if got, width := names(l); strings.Join(got, " ") != "socket api image mode emphasis" || width != 198 {
		t.Errorf("no objects: %v (%d wide)", got, width)
	}
}

// Секции над картой — почти поровну (разница — остаток в знак-другой);
// у Sentinel image не уже ImageMinS2, а в тесноте socket уходит раньше.
func TestTopSectionsEqual(t *testing.T) {
	all := [nPanels]bool{true, true}
	l := newLayout(200, 40, all)
	lo, hi := 1<<30, 0
	for _, sp := range l.sections[:len(l.sections)-1] { // emphasis — над objects
		lo, hi = min(lo, sp.w), max(hi, sp.w)
	}
	if hi-lo > 3 {
		t.Errorf("unequal: %v", l.sections)
	}
	s2 := sectionMinW
	s2[secImage] = ImageMinS2
	for _, c := range []struct {
		w    int
		want string
	}{
		{200, "socket api image mode emphasis"},
		{179, "socket api image mode emphasis"},
		{178, "api image mode emphasis"},
		{146, "api image mode emphasis"},
		{145, "api mode emphasis"},
	} {
		l := newLayoutMin(c.w, 40, all, s2)
		var got []string
		for _, sp := range l.sections {
			got = append(got, sectionNames[sp.sec])
			if sp.sec == secImage && sp.w < ImageMinS2 {
				t.Errorf("sentinel %d: image %d wide", c.w, sp.w)
			}
		}
		if strings.Join(got, " ") != c.want {
			t.Errorf("sentinel %d: %v, want %s", c.w, got, c.want)
		}
	}
}

// screen — кадр модели m в окне w×h.
func screen(m model, w, h int) string {
	mm, _ := m.Update(tea.WindowSizeMsg{Width: w, Height: h})
	return mm.(model).render()
}

// Кадр любого размера ровно заполняет окно: h строк по w знаков, рамка
// сомкнута (углы на местах).
func TestFrameFills(t *testing.T) {
	views := map[string]model{
		"plain":   newModel(settings{}, nil),
		"no top":  newModel(settings{HideTop: true}, nil),
		"no obj":  newModel(settings{HideObjects: true}, nil),
		"none":    newModel(settings{HideTop: true, HideObjects: true}, nil),
		"menu":    func() model { m := newModel(settings{}, nil); m.menu = menuPanels; return m }(),
		"help":    func() model { m := newModel(settings{}, nil); m.help = true; return m }(),
		"focused": func() model { m := newModel(settings{}, nil); m.focus = focusObjects; return m }(),
		"error":   newModel(settings{}, errTest),
	}
	for name, m := range views {
		for _, sz := range [][2]int{{MinW, MinH}, {40, 12}, {80, 24}, {120, 35}, {200, 60}, {331, 90}} {
			w, h := sz[0], sz[1]
			lines := strings.Split(screen(m, w, h), "\n")
			if len(lines) != h {
				t.Errorf("%s %d×%d: %d lines", name, w, h, len(lines))
				continue
			}
			for i, l := range lines[:h-1] { // последняя — подсказки, она короче
				if lipgloss.Width(l) != w {
					t.Errorf("%s %d×%d: line %d is %d wide: %q", name, w, h, i, lipgloss.Width(l), ansi.Strip(l))
				}
			}
			top, bottom := []rune(ansi.Strip(lines[0])), []rune(ansi.Strip(lines[h-2]))
			if top[0] != '┌' || top[w-1] != '┐' || bottom[0] != '└' || bottom[w-1] != '┘' {
				t.Errorf("%s %d×%d: frame corners broken:\n%s", name, w, h, ansi.Strip(strings.Join(lines, "\n")))
			}
		}
	}
}

// Стыки: секции блока сверху ┬ и снизу ┴, линия objects под блоком ┼ и
// внизу ┴; под картой — низ рамки.
func TestFrameJoints(t *testing.T) {
	m := newModel(settings{}, nil)
	w, h := 160, 40
	lines := strings.Split(ansi.Strip(screen(m, w, h)), "\n")
	l := newLayout(w, h, [nPanels]bool{true, true})
	at := func(row, col int) rune { return []rune(lines[row])[col] }
	dump := strings.Join(lines, "\n")
	col := 0
	for i, sp := range l.sections[:len(l.sections)-1] {
		col += sp.w + 1
		if i < len(l.sections)-2 && (at(0, col) != '┬' || at(TopH+1, col) != '┴') {
			t.Errorf("section %d line: top %q rule %q\n%s", i, at(0, col), at(TopH+1, col), dump)
		}
	}
	obj := 1 + l.mapW // линия objects
	if col != obj || at(0, obj) != '┬' || at(TopH+1, obj) != '┼' || at(h-2, obj) != '┴' {
		t.Errorf("objects line at %d (sections end %d): top %q rule %q bottom %q\n%s",
			obj, col, at(0, obj), at(TopH+1, obj), at(h-2, obj), dump)
	}
	if at(TopH+1, 0) != '├' || at(TopH+1, w-1) != '┤' {
		t.Errorf("rule under top: %q … %q", at(TopH+1, 0), at(TopH+1, w-1))
	}
	if row := TopH + 2 + l.mapH; at(row, 0) != '└' || at(row, w-1) != '┘' { // под картой — сразу низ рамки
		t.Errorf("bottom: left %q right %q\n%s", at(row, 0), at(row, w-1), dump)
	}
}

var errTest = errString("broken file")

type errString string

func (e errString) Error() string { return string(e) }
