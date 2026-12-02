package main

import (
	"math"
	"testing"

	"magicos/internal/theme"
)

// Теги дороги: мост, тоннель, одностороннее движение (и подразумеваемое
// у магистрали и кольца), номер трассы.
func TestRoadTags(t *testing.T) {
	tg := roadTags(osmTags{"highway", "primary", "bridge", "viaduct", "oneway", "-1", "ref", "М-18"}, "major_road", "primary")
	if tg["is_bridge"] != true || tg["oneway"] != int64(-1) || tg["ref"] != "М-18" || tg["is_tunnel"] != nil {
		t.Errorf("primary %v", tg)
	}
	if tg := roadTags(osmTags{"highway", "motorway"}, "highway", "motorway"); tg["oneway"] != int64(1) {
		t.Errorf("motorway %v", tg)
	}
	if tg := roadTags(osmTags{"highway", "motorway", "oneway", "no"}, "highway", "motorway"); tg["oneway"] != nil {
		t.Errorf("two-way motorway %v", tg)
	}
	if tg := roadTags(osmTags{"highway", "residential", "junction", "roundabout", "tunnel", "yes"}, "minor_road", "residential"); tg["oneway"] != int64(1) || tg["is_tunnel"] != true {
		t.Errorf("roundabout %v", tg)
	}
}

// Классы дорог: съезд — тоньше своей дороги, тропы — только крупно.
func TestRoadClass(t *testing.T) {
	f := func(d string) feature { return feature{tags: map[string]any{"kind": "x", "kind_detail": d}} }
	for _, c := range []struct {
		d    string
		z    int
		want string
	}{
		{"motorway", 10, "motorway"}, {"trunk_link", 14, "trunk~link"}, {"living_street", 14, "local"},
		{"service", 14, "street"}, {"footway", 14, ""}, {"footway", 15, "path"}, {"steps", 16, "steps"},
	} {
		if got := roadClass(f(c.d), c.z); got != c.want {
			t.Errorf("%s z%d: %q, want %q", c.d, c.z, got, c.want)
		}
	}
	s := vecStyle{c: testColors(), emph: emphNormal}
	if a, b := s.style("trunk~link"), s.style("trunk"); a.w >= b.w || a.c != b.c {
		t.Errorf("link %+v, road %+v", a, b)
	}
	for _, n := range roadOrder {
		if s.style(n).c == nil {
			t.Errorf("%s: no color", n)
		}
	}
}

// Стрелки вдоль линии: через шаг, первая — на полшага; направление — по
// линии; короткая линия — одна стрелка посередине.
func TestArrowsAlong(t *testing.T) {
	as := arrowsAlong([][2]float32{{0, 0}, {100, 0}, {100, 200}}, 120)
	near := func(a, b float32) bool { return math.Abs(float64(a-b)) < 1e-3 }
	if len(as) != 2 || !near(as[0][0], 60) || as[0][2] != 1 || !near(as[1][0], 100) || !near(as[1][1], 80) || as[1][3] != 1 {
		t.Errorf("arrows %v", as)
	}
	if as := arrowsAlong([][2]float32{{0, 0}, {50, 0}}, 120); len(as) != 1 || as[0][0] != 25 {
		t.Errorf("short %v", as)
	}
	if as := arrowsAlong([][2]float32{{0, 0}, {10, 0}}, 120); len(as) != 0 {
		t.Errorf("tiny %v", as)
	}
}

// testColors — цвета карты тёмной темы.
func testColors() theme.MapColors { return theme.New(true).Map }

// Виды железных дорог и их цвета во всех акцентах; метро в акценте rail
// рисуется над дорогами (уровень земли), в обычном — в тоннеле.
func TestRailClass(t *testing.T) {
	f := func(d string, tags ...any) feature {
		m := map[string]any{"kind": "rail", "kind_detail": d}
		for i := 0; i+1 < len(tags); i += 2 {
			m[tags[i].(string)] = tags[i+1]
		}
		return feature{tags: m}
	}
	for _, c := range []struct {
		f    feature
		want string
	}{
		{f("rail"), "rail"}, {f("rail", "service", "yard"), "yard"}, {f("tram"), "tram"},
		{f("subway", "is_tunnel", true), "subway"}, {f("narrow_gauge"), "narrow"},
		{f("light_rail"), "light"}, {f("disused"), "disused"},
	} {
		if got := railClass(c.f, 14); got != c.want {
			t.Errorf("%v: %q, want %q", c.f.tags, got, c.want)
		}
	}
	if railClass(f("platform"), 14) != "" || railClass(f("platform"), 15) != "platform" {
		t.Error("platform zoom")
	}
	for e := range emphNames {
		s := vecStyle{c: testColors(), emph: e}
		for _, n := range railOrder {
			if s.style(n).c == nil {
				t.Errorf("%s emph %d: no color", n, e)
			}
		}
	}
	// Метро в акценте rail — лиловое, трамвай — не цвета главных путей.
	s := vecStyle{c: testColors(), emph: emphRail}
	if s.style("subway").c == s.style("rail").c || s.style("tram").c == s.style("rail").c {
		t.Error("rail accent colors not distinct")
	}
}
