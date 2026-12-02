package main

import (
	"math"
	"strconv"
	"strings"
)

// Прочие объекты карты (слой misc): линии — взлётные полосы и рулёжки,
// паромы, ЛЭП, канатные дороги, стены, заборы, живые изгороди, обрывы,
// пирсы, волноломы, плотины; точки — вершины, перевалы, станции и
// остановки, опоры ЛЭП. Площади (аэродромы, перроны, пирсы, плотины,
// заповедники) — в landuse (landKinds). Плюс виды зданий и их высота.

// miscLines — линия OSM → вид и с какого зума видна. Первое совпадение
// — главное.
var miscLines = []struct {
	key, val, kind string
	from           int
}{
	{"aeroway", "runway", "runway", 10},
	{"aeroway", "taxiway", "taxiway", 13},
	{"route", "ferry", "ferry", 7},
	{"power", "line", "power", 12},
	{"power", "minor_line", "power_minor", 15},
	{"power", "cable", "", 0}, // под землёй — не видно
	{"natural", "cliff", "cliff", 13},
	{"man_made", "pier", "pier", 14},
	{"man_made", "breakwater", "breakwater", 14},
	{"man_made", "groyne", "breakwater", 14},
	{"waterway", "dam", "dam", 13},
	{"waterway", "weir", "dam", 14},
	{"barrier", "wall", "wall", 15},
	{"barrier", "city_wall", "wall", 14},
	{"barrier", "retaining_wall", "wall", 15},
	{"barrier", "fence", "fence", 15},
	{"barrier", "hedge", "hedge", 15},
}

// miscLine — вид прочей линии и с какого зума; "" — не она.
func miscLine(t osmTags) (kind string, from int) {
	if a := t.get("aerialway"); a != "" && a != "station" && a != "pylon" {
		return "aerialway", 12
	}
	for _, m := range miscLines {
		if t.get(m.key) == m.val {
			return m.kind, m.from
		}
	}
	return "", 0
}

// miscPoint — вид прочей точки и с какого зума; "" — не она.
func miscPoint(t osmTags) (kind string, from int) {
	switch t.get("natural") {
	case "peak", "volcano":
		return "peak", 11
	case "saddle":
		return "saddle", 14
	}
	switch t.get("railway") {
	case "station":
		if t.get("station") == "subway" {
			return "metro", 13
		}
		return "station", 11
	case "halt":
		return "halt", 13
	case "tram_stop":
		return "tram_stop", 15
	}
	if t.get("power") == "tower" {
		return "tower", 15
	}
	if t.get("name") != "" { // только подпись, без значка
		switch t.get("natural") {
		case "bay", "strait", "cape":
			return t.get("natural"), 11
		}
		switch t.get("place") {
		case "sea", "ocean":
			return "sea", 5
		case "island":
			return "island", 10
		case "islet":
			return "island", 14
		}
	}
	return "", 0
}

// LabelPx — площадь подписывается, когда она размером с столько пикселей.
const LabelPx = 120

// areaLabel — подпись площади с именем: вид (water — озёра и
// водохранилища, island, airport, nature — леса, парки, заповедники) и с
// какого зума; "" — не подписывать.
func areaLabel(t osmTags, box [4]float64) (kind string, from int) {
	if t.get("name") == "" {
		return "", 0
	}
	size := max(box[2]-box[0], box[3]-box[1]) * TileSize
	z := MaxDataZoom
	if size > 0 {
		z = min(max(int(math.Ceil(math.Log2(LabelPx/size))), 0), MaxDataZoom)
	}
	switch {
	case isBuilding(t):
		return "", 0
	case isWaterArea(t):
		return "water", max(z, 8)
	case t.get("place") == "island" || t.get("place") == "islet":
		return "island", max(z, 9)
	}
	switch k, _ := landKind(t); k {
	case "airport":
		return "airport", max(z, 10)
	case "forest", "park", "reserve", "grass", "scrub", "wetland", "sand", "rock", "glacier", "cemetery":
		return "nature", max(z, 10)
	}
	return "", 0
}

// pointTags — теги прочей точки: вид, имя, высота над морем (метры).
func pointTags(t osmTags, kind string) map[string]any {
	tags := map[string]any{"kind": kind}
	if n := t.get("name"); n != "" {
		tags["name"] = n
	}
	if e, ok := meters(t.get("ele")); ok {
		tags["ele"] = int64(e)
	}
	return tags
}

// meters — число метров из значения тега («1234», «1234 m», «12.5»).
func meters(v string) (float64, bool) {
	v = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(v), "m"))
	f, err := strconv.ParseFloat(strings.ReplaceAll(v, ",", "."), 64)
	return f, err == nil
}

// buildingClass — вид здания для цвета: промышленное, храм, общественное,
// хозяйственное (гаражи, сараи); "" — остальные.
func buildingClass(t osmTags) string {
	switch t.get("building") {
	case "industrial", "warehouse", "factory", "manufacture", "hangar", "storage_tank", "silo", "service":
		return "industrial"
	case "church", "cathedral", "chapel", "mosque", "synagogue", "temple", "shrine", "religious", "monastery":
		return "religious"
	case "school", "university", "college", "hospital", "kindergarten", "public", "civic", "government",
		"train_station", "transportation", "museum", "stadium", "sports_hall":
		return "public"
	case "garage", "garages", "shed", "roof", "carport", "hut", "greenhouse", "cabin", "kiosk":
		return "minor"
	}
	if t.get("amenity") == "place_of_worship" {
		return "religious"
	}
	return ""
}

// buildingHeight — высота здания в метрах: тег height или этажи по 3 м;
// 0 — неизвестна.
func buildingHeight(t osmTags) int64 {
	if h, ok := meters(t.get("height")); ok && h > 0 {
		return int64(h + 0.5)
	}
	if l, ok := meters(t.get("building:levels")); ok && l > 0 {
		return int64(l*3 + 0.5)
	}
	return 0
}
