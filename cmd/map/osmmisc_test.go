package main

import "testing"

// Прочие линии и точки, виды и высота зданий.
func TestMisc(t *testing.T) {
	for _, c := range []struct {
		tags osmTags
		kind string
	}{
		{osmTags{"aeroway", "runway"}, "runway"}, {osmTags{"route", "ferry"}, "ferry"},
		{osmTags{"power", "line"}, "power"}, {osmTags{"power", "cable"}, ""},
		{osmTags{"aerialway", "cable_car"}, "aerialway"}, {osmTags{"aerialway", "pylon"}, ""},
		{osmTags{"barrier", "hedge"}, "hedge"}, {osmTags{"natural", "cliff"}, "cliff"},
		{osmTags{"highway", "primary"}, ""},
	} {
		if k, _ := miscLine(c.tags); k != c.kind {
			t.Errorf("line %v: %q, want %q", c.tags, k, c.kind)
		}
		if k, _ := miscLine(c.tags); k != "" && testColors().Misc[k] == nil {
			t.Errorf("line %s: no color", k)
		}
	}
	for _, c := range []struct {
		tags osmTags
		kind string
	}{
		{osmTags{"natural", "peak"}, "peak"}, {osmTags{"railway", "station"}, "station"},
		{osmTags{"railway", "station", "station", "subway"}, "metro"}, {osmTags{"railway", "halt"}, "halt"},
		{osmTags{"power", "tower"}, "tower"}, {osmTags{"amenity", "cafe"}, ""},
	} {
		if k, _ := miscPoint(c.tags); k != c.kind {
			t.Errorf("point %v: %q, want %q", c.tags, k, c.kind)
		}
		if k, _ := miscPoint(c.tags); k != "" && testColors().Misc[k] == nil {
			t.Errorf("point %s: no color", k)
		}
	}
	if tg := pointTags(osmTags{"natural", "peak", "name", "Ай-Петри", "ele", "1234 m"}, "peak"); tg["ele"] != int64(1234) || tg["name"] != "Ай-Петри" {
		t.Errorf("peak %v", tg)
	}
	if b := buildingClass(osmTags{"building", "church"}); b != "religious" {
		t.Errorf("church: %q", b)
	}
	if b := buildingClass(osmTags{"building", "yes", "amenity", "place_of_worship"}); b != "religious" {
		t.Errorf("worship: %q", b)
	}
	if h := buildingHeight(osmTags{"building", "yes", "building:levels", "9"}); h != 27 {
		t.Errorf("levels: %d", h)
	}
	if h := buildingHeight(osmTags{"building", "yes", "height", "12.4"}); h != 12 {
		t.Errorf("height: %d", h)
	}
	for k := range testColors().Buildings {
		found := false
		for _, b := range buildingOrder {
			found = found || b == k
		}
		if !found {
			t.Errorf("building %q not drawn", k)
		}
	}
}

// Подписи площадей: большая — раньше, маленькая — позже; здания и
// безымянные — нет.
func TestAreaLabel(t *testing.T) {
	big, small := [4]float64{0, 0, 1e-3, 1e-3}, [4]float64{0, 0, 1e-6, 1e-6}
	kb, zb := areaLabel(osmTags{"natural", "water", "name", "Сасык"}, big)
	ks, zs := areaLabel(osmTags{"natural", "water", "name", "Пруд"}, small)
	if kb != "water" || ks != "water" || zb >= zs {
		t.Errorf("water: %s z%d, %s z%d", kb, zb, ks, zs)
	}
	if k, _ := areaLabel(osmTags{"natural", "wood"}, big); k != "" {
		t.Error("nameless wood labelled")
	}
	if k, _ := areaLabel(osmTags{"building", "yes", "name", "x"}, big); k != "" {
		t.Error("building labelled")
	}
	if k, _ := areaLabel(osmTags{"aeroway", "aerodrome", "name", "x"}, big); k != "airport" {
		t.Errorf("airport: %q", k)
	}
}
