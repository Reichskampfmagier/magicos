package main

import (
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
)

// Перевод файла OSM (pbf.go) в объекты карты — те же слои и виды, что
// ждёт рисовалка (vrender.go) и подписи (labels.go): water, landuse,
// buildings, roads, boundaries, places. Координаты — доли мира Web
// Mercator (0…1), у каждого объекта — с какого зума он виден.
//
// Два прохода по файлу:
//  1. отношения: какие линии понадобятся для контуров (мультиполигоны,
//     районы и границы);
//  2. узлы (координаты — в памяти), линии, отношения: объекты.
//
// Районы, нарисованные в OSM контуром, получают точку для подписи —
// середину самого широкого места контура.

// MaxDataZoom — самый крупный зум тайлов; крупнее — увеличенный кусок.
const MaxDataZoom = 15

// wpt — точка в долях мира Web Mercator: x и y от 0 до 1.
type wpt struct{ X, Y float64 }

// toWorld — точка OSM (1e-7 градуса) в доли мира.
func toWorld(lat, lon int32) wpt {
	x, y := project(float64(lat)/1e7, float64(lon)/1e7, 0)
	return wpt{x / TileSize, y / TileSize}
}

// vfeat — объект карты: слой, вид геометрии, теги MVT, с какого зума
// виден, части (точки, линии или кольца: внешнее, потом его дыры) и
// охватывающий прямоугольник.
type vfeat struct {
	layer   string
	typ     geomType
	minZoom int
	src     int64          // откуда в OSM (nodeKey, wayKey, relKey)
	tags    map[string]any // string, int64, float64, bool
	parts   [][]wpt
	box     [4]float64 // x0, y0, x1, y1
}

// bound — охватывающий прямоугольник частей.
func bound(parts [][]wpt) [4]float64 {
	b := [4]float64{math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)}
	for _, p := range parts {
		for _, q := range p {
			b[0], b[1], b[2], b[3] = min(b[0], q.X), min(b[1], q.Y), max(b[2], q.X), max(b[3], q.Y)
		}
	}
	return b
}

// sizeZoom — с какого зума площадной объект размером box заметен (больше
// пары пикселей), но не раньше from.
func sizeZoom(box [4]float64, from int) int {
	s := max(box[2]-box[0], box[3]-box[1]) * TileSize
	if s <= 0 {
		return MaxDataZoom
	}
	z := int(math.Ceil(math.Log2(3 / s)))
	return min(max(z, from), MaxDataZoom)
}

// roadKind — дорога OSM по видам рисовалки (roadClass): вид, уточнение и с
// какого зума видна; kind "" — не дорога.
func roadKind(t osmTags) (kind, detail string, minZoom int) {
	if rw := t.get("railway"); rw != "" {
		switch rw {
		case "rail", "preserved":
			if t.get("service") != "" {
				return "rail", "rail", 12
			}
			return "rail", "rail", 8
		case "narrow_gauge":
			return "rail", rw, 10
		case "subway":
			return "rail", rw, 10
		case "light_rail", "tram", "funicular", "monorail", "miniature":
			return "rail", rw, 12
		case "disused", "construction":
			return "rail", rw, 13
		case "platform":
			return "rail", rw, 14
		}
		return "", "", 0
	}
	switch hw := t.get("highway"); hw {
	case "motorway", "trunk":
		return "highway", hw, 6
	case "motorway_link", "trunk_link":
		return "highway", hw, 11
	case "primary":
		return "major_road", hw, 8
	case "secondary":
		return "major_road", hw, 9
	case "tertiary":
		return "major_road", hw, 10
	case "primary_link", "secondary_link", "tertiary_link":
		return "major_road", hw, 12
	case "residential", "unclassified", "road", "living_street":
		return "minor_road", hw, 12
	case "service":
		return "minor_road", "service", 13
	case "pedestrian", "track", "busway":
		return "other", hw, 13
	case "footway", "path", "cycleway", "steps", "bridleway", "corridor":
		return "path", hw, 14
	}
	return "", "", 0
}

// roadTags — теги дороги или железной дороги для рисовалки и подписей:
// вид, уточнение, имя, номер трассы, мост, тоннель, одностороннее
// движение (1 — по линии, -1 — против).
func roadTags(t osmTags, kind, detail string) map[string]any {
	tags := map[string]any{"kind": kind, "kind_detail": detail}
	if n := t.get("name"); n != "" {
		tags["name"] = n
	}
	if r := t.get("ref"); r != "" && kind != "rail" {
		tags["ref"] = r
	}
	if s := t.get("service"); s != "" && kind == "rail" {
		tags["service"] = s
	}
	yes := func(k string) bool { v := t.get(k); return v != "" && v != "no" }
	if yes("bridge") {
		tags["is_bridge"] = true
	}
	if yes("tunnel") || t.get("location") == "underground" || t.get("covered") == "yes" {
		tags["is_tunnel"] = true
	}
	if kind != "rail" {
		switch t.get("oneway") {
		case "yes", "1", "true":
			tags["oneway"] = int64(1)
		case "-1", "reverse":
			tags["oneway"] = int64(-1)
		case "no":
		default:
			if detail == "motorway" || detail == "motorway_link" || t.get("junction") == "roundabout" {
				tags["oneway"] = int64(1)
			}
		}
	}
	return tags
}

// landKinds — площади земли: тег и значение → вид для рисовалки
// (theme.MapArea) и с какого зума видна (не раньше, чем станет заметна
// по размеру). Первое совпадение — главное: болото с лесом — болото.
var landKinds = []struct {
	key, val, kind string
	from           int
}{
	{"aeroway", "runway", "runway", 12},
	{"aeroway", "apron", "apron", 13},
	{"aeroway", "aerodrome", "airport", 9},
	{"man_made", "pier", "pier", 13},
	{"man_made", "breakwater", "pier", 13},
	{"waterway", "dam", "dam", 13},
	{"natural", "glacier", "glacier", 5},
	{"natural", "wetland", "wetland", 9},
	{"landuse", "military", "military", 9},
	{"military", "danger_area", "military", 9},
	{"natural", "wood", "forest", 6},
	{"landuse", "forest", "forest", 6},
	{"natural", "scrub", "scrub", 9},
	{"natural", "heath", "scrub", 9},
	{"leisure", "park", "park", 9},
	{"leisure", "garden", "park", 12},
	{"leisure", "dog_park", "park", 13},
	{"leisure", "golf_course", "grass", 10},
	{"leisure", "pitch", "pitch", 13},
	{"leisure", "stadium", "pitch", 12},
	{"leisure", "track", "pitch", 13},
	{"leisure", "playground", "pitch", 14},
	{"leisure", "sports_centre", "pitch", 13},
	{"landuse", "cemetery", "cemetery", 11},
	{"amenity", "grave_yard", "cemetery", 12},
	{"landuse", "orchard", "orchard", 10},
	{"landuse", "vineyard", "orchard", 10},
	{"landuse", "plant_nursery", "orchard", 11},
	{"landuse", "allotments", "allotments", 11},
	{"landuse", "grass", "grass", 11},
	{"landuse", "meadow", "grass", 9},
	{"landuse", "village_green", "grass", 12},
	{"landuse", "recreation_ground", "grass", 11},
	{"natural", "grassland", "grass", 9},
	{"landuse", "farmland", "farmland", 8},
	{"landuse", "farmyard", "farmland", 11},
	{"landuse", "greenhouse_horticulture", "farmland", 11},
	{"natural", "beach", "sand", 10},
	{"natural", "sand", "sand", 9},
	{"natural", "bare_rock", "rock", 9},
	{"natural", "scree", "rock", 10},
	{"natural", "shingle", "rock", 10},
	{"landuse", "quarry", "quarry", 10},
	{"landuse", "landfill", "quarry", 10},
	{"landuse", "brownfield", "quarry", 12},
	{"landuse", "construction", "quarry", 12},
	{"landuse", "residential", "residential", 10},
	{"landuse", "commercial", "commercial", 11},
	{"landuse", "retail", "commercial", 11},
	{"landuse", "industrial", "industrial", 10},
	{"landuse", "railway", "industrial", 11},
	{"landuse", "port", "industrial", 10},
	{"railway", "platform", "platform", 14},
	{"public_transport", "platform", "platform", 14},
	{"amenity", "school", "civic", 12},
	{"amenity", "university", "civic", 11},
	{"amenity", "college", "civic", 12},
	{"amenity", "kindergarten", "civic", 13},
	{"amenity", "hospital", "civic", 11},
	{"landuse", "education", "civic", 12},
	{"landuse", "religious", "civic", 13},
	{"leisure", "nature_reserve", "reserve", 8},
	{"boundary", "national_park", "reserve", 7},
	{"boundary", "protected_area", "reserve", 8},
}

// landKind — вид площади земли и с какого зума её показывать; "" — не она.
func landKind(t osmTags) (kind string, from int) {
	for _, k := range landKinds {
		if t.get(k.key) == k.val {
			return k.kind, k.from
		}
	}
	return "", 0
}

// hasLand — площадь земли (landKind).
func hasLand(t osmTags) bool { k, _ := landKind(t); return k != "" }

// isWaterArea — водоём площадью.
func isWaterArea(t osmTags) bool {
	switch {
	case t.get("natural") == "water", t.get("waterway") == "riverbank":
		return true
	}
	switch t.get("landuse") {
	case "reservoir", "basin":
		return true
	}
	return false
}

// otherLine — линия, которая сама даёт объект, кроме дорог и рек (их
// узнают roadKind и waterLineZoom): берег и прочие линии (miscLine).
func otherLine(t osmTags) bool {
	k, _ := miscLine(t)
	return t.get("natural") == "coastline" || k != ""
}

// CoastZoom — с какого зума виден морской берег.
const CoastZoom = 4

// waterLineZoom — река или ручей линией: с какого зума; 0 — не вода.
func waterLineZoom(t osmTags) int {
	switch t.get("waterway") {
	case "river":
		return 8
	case "canal":
		return 11
	case "tidal_channel":
		return 12
	case "stream":
		return 13
	case "drain", "ditch":
		return 14
	}
	return 0
}

// isBuilding — здание.
func isBuilding(t osmTags) bool {
	b := t.get("building")
	return b != "" && b != "no"
}

// placeKind — место по видам подписей (placeLabelOf): вид, уточнение и с
// какого зума подписывать; kind "" — не подписывать.
func placeKind(t osmTags) (kind, detail string, minZoom int) {
	switch p := t.get("place"); p {
	case "city":
		z := 6
		if pop, _ := strconv.Atoi(t.get("population")); pop >= 500_000 {
			z = 4
		}
		return "locality", "city", z
	case "town":
		return "locality", "town", 8
	case "village":
		return "locality", "village", 11
	case "hamlet":
		return "locality", "hamlet", 13
	case "borough", "suburb":
		return "macrohood", p, 11
	case "quarter", "neighbourhood":
		return "neighbourhood", p, 13
	}
	return "", "", 0
}

// populationRank — значимость по населению, 0…15.
func populationRank(t osmTags) int64 {
	pop, _ := strconv.ParseFloat(strings.ReplaceAll(t.get("population"), " ", ""), 64)
	if pop < 1 {
		return 0
	}
	return int64(min(math.Log2(pop)*0.75, 15))
}

// isArea — замкнутая линия с такими тегами — площадь, а не линия.
func isArea(t osmTags) bool {
	if t.get("area") == "yes" {
		return true
	}
	if t.get("area") == "no" {
		return false
	}
	return isBuilding(t) || isWaterArea(t) || hasLand(t) || t.get("place") != ""
}

// osmConverter — состояние перевода.
type osmConverter struct {
	// Узлы: номера по возрастанию и координаты.
	nodeIDs  []int64
	nodeLat  []int32
	nodeLon  []int32
	unsorted bool

	need    map[int64]bool    // линии, нужные отношениям
	members map[int64]*member // их геометрия
	sea     map[int64]bool    // из них — границы по морю (maritime=yes)
	places  map[string][]wpt  // места-точки по имени: контур с тем же именем не дублирует
	feats   []vfeat
	border  map[int64]int // линии границ уже выведены: где в feats
	tagSets map[string]map[string]any
	cur     int64 // откуда объект, который сейчас выводится (srcKey)
}

// newConverter — пустой перевод.
func newConverter() *osmConverter {
	return &osmConverter{need: map[int64]bool{}, members: map[int64]*member{}, sea: map[int64]bool{}, places: map[string][]wpt{},
		border: map[int64]int{}, tagSets: map[string]map[string]any{}}
}

// Откуда объект: вид и номер в OSM одним числом.
func nodeKey(id int64) int64 { return id*4 + 1 }
func wayKey(id int64) int64  { return id*4 + 2 }
func relKey(id int64) int64  { return id*4 + 3 }

// member — линия, нужная отношению: номера крайних узлов и точки.
type member struct {
	first, last int64
	pts         []wpt
}

// coord — координаты узла id; false — узла в файле нет.
func (c *osmConverter) coord(id int64) (wpt, bool) {
	i := sort.Search(len(c.nodeIDs), func(i int) bool { return c.nodeIDs[i] >= id })
	if i == len(c.nodeIDs) || c.nodeIDs[i] != id {
		return wpt{}, false
	}
	return toWorld(c.nodeLat[i], c.nodeLon[i]), true
}

// line — точки линии; узлы, которых нет (за краем выгрузки), пропускаются.
func (c *osmConverter) line(refs []int64) []wpt {
	pts := make([]wpt, 0, len(refs))
	for _, r := range refs {
		if p, ok := c.coord(r); ok {
			pts = append(pts, p)
		}
	}
	return pts
}

// sortNodes — узлы по номерам, если в файле они шли не по порядку.
func (c *osmConverter) sortNodes() {
	if !c.unsorted {
		return
	}
	idx := make([]int, len(c.nodeIDs))
	for i := range idx {
		idx[i] = i
	}
	sort.Slice(idx, func(a, b int) bool { return c.nodeIDs[idx[a]] < c.nodeIDs[idx[b]] })
	ids, lat, lon := make([]int64, len(idx)), make([]int32, len(idx)), make([]int32, len(idx))
	for i, j := range idx {
		ids[i], lat[i], lon[i] = c.nodeIDs[j], c.nodeLat[j], c.nodeLon[j]
	}
	c.nodeIDs, c.nodeLat, c.nodeLon, c.unsorted = ids, lat, lon, false
}

// borderLevels — уровни административных границ, которые рисуются: 2 —
// страны, 4 — области, 6 — районы; значение — порядок (меньше — крупнее).
var borderLevels = map[string]int{"2": 0, "4": 1, "6": 2}

// borderZoom — с какого зума видна граница уровня lvl.
func borderZoom(lvl string) int {
	if lvl == "6" {
		return 9
	}
	return 0
}

// relWanted — отношение даёт объект: контур (мультиполигон или граница с
// тегами площади) или линии границы страны или области.
func relWanted(t osmTags) (area, border bool) {
	switch t.get("type") {
	case "multipolygon":
		return isArea(t) || isBuilding(t), false
	case "boundary":
		if t.get("boundary") == "administrative" {
			_, border = borderLevels[t.get("admin_level")]
		}
		_, _, z := placeKind(t)
		return z > 0 || hasLand(t), border
	}
	return false, false
}

// add — объект в выдачу.
func (c *osmConverter) add(f vfeat) {
	f.box = bound(f.parts)
	if f.src == 0 {
		f.src = c.cur
	}
	f.tags = c.intern(f.tags)
	c.feats = append(c.feats, f)
}

// intern — одинаковые наборы тегов (у всех зданий один) хранятся один раз.
func (c *osmConverter) intern(t map[string]any) map[string]any {
	ks := make([]string, 0, len(t))
	for k := range t {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	var b strings.Builder
	for _, k := range ks {
		fmt.Fprintf(&b, "%s\x00%T\x00%v\x00", k, t[k], t[k])
	}
	key := b.String()
	if s, ok := c.tagSets[key]; ok {
		return s
	}
	c.tagSets[key] = t
	return t
}

// node — узел с тегами: место или адрес.
func (c *osmConverter) node(id int64, p wpt, t osmTags) {
	c.cur = nodeKey(id)
	if kind, detail, z := placeKind(t); kind != "" && t.get("name") != "" {
		c.add(vfeat{layer: "places", typ: geomPoint, minZoom: z, parts: [][]wpt{{p}}, tags: map[string]any{
			"name": t.get("name"), "kind": kind, "kind_detail": detail, "min_zoom": int64(z),
			"population_rank": populationRank(t),
		}})
		c.places[t.get("name")] = append(c.places[t.get("name")], p)
	}
	if n := t.get("addr:housenumber"); n != "" {
		c.add(vfeat{layer: "buildings", typ: geomPoint, minZoom: MaxDataZoom, parts: [][]wpt{{p}},
			tags: map[string]any{"kind": "address", "addr_housenumber": n}})
	}
	if kind, z := miscPoint(t); kind != "" {
		c.add(vfeat{layer: "misc", typ: geomPoint, minZoom: z, parts: [][]wpt{{p}}, tags: pointTags(t, kind)})
	}
}

// way — линия: запомнить для отношений и вывести, если она — объект.
func (c *osmConverter) way(id int64, refs []int64, t osmTags) {
	c.cur = wayKey(id)
	if len(refs) < 2 {
		return
	}
	var pts []wpt
	if c.need[id] {
		pts = c.line(refs)
		c.members[id] = &member{refs[0], refs[len(refs)-1], pts}
		if t.get("maritime") == "yes" {
			c.sea[id] = true
		}
	}
	if t == nil {
		return
	}
	if pts == nil {
		pts = c.line(refs)
	}
	if len(pts) < 2 {
		return
	}
	closed := refs[0] == refs[len(refs)-1] && len(pts) >= 4
	if closed && isArea(t) {
		c.area([][]wpt{orient(pts, true)}, t)
		return
	}
	if kind, detail, z := roadKind(t); kind != "" {
		c.add(vfeat{layer: "roads", typ: geomLine, minZoom: z, parts: [][]wpt{pts}, tags: roadTags(t, kind, detail)})
		return
	}
	if z := waterLineZoom(t); z > 0 {
		tags := map[string]any{"kind": t.get("waterway")}
		if n := t.get("name"); n != "" {
			tags["name"] = n
		}
		if t.get("tunnel") != "" && t.get("tunnel") != "no" {
			tags["is_tunnel"] = true
		}
		c.add(vfeat{layer: "water", typ: geomLine, minZoom: z, parts: [][]wpt{pts}, tags: tags})
		return
	}
	if t.get("natural") == "coastline" {
		c.add(vfeat{layer: "water", typ: geomLine, minZoom: CoastZoom, parts: [][]wpt{pts}, tags: map[string]any{"kind": "coastline"}})
		return
	}
	if kind, z := miscLine(t); kind != "" {
		c.add(vfeat{layer: "misc", typ: geomLine, minZoom: z, parts: [][]wpt{pts}, tags: map[string]any{"kind": kind}})
	}
}

// area — площадь (кольца: внешнее, потом его дыры, и так для каждого
// внешнего) с тегами t.
func (c *osmConverter) area(rings [][]wpt, t osmTags) {
	box := bound(rings)
	switch {
	case isBuilding(t):
		tags := map[string]any{"kind": "building"}
		if b := buildingClass(t); b != "" {
			tags["kind_detail"] = b
		}
		if h := buildingHeight(t); h > 0 {
			tags["height"] = h
		}
		c.add(vfeat{layer: "buildings", typ: geomPolygon, minZoom: 14, parts: rings, tags: tags})
		if n := t.get("addr:housenumber"); n != "" {
			c.add(vfeat{layer: "buildings", typ: geomPoint, minZoom: MaxDataZoom, parts: [][]wpt{{labelPoint(rings)}},
				tags: map[string]any{"kind": "address", "addr_housenumber": n}})
		}
	case isWaterArea(t):
		c.add(vfeat{layer: "water", typ: geomPolygon, minZoom: sizeZoom(box, 4), parts: rings, tags: map[string]any{"kind": "water"}})
	case hasLand(t):
		kind, from := landKind(t)
		c.add(vfeat{layer: "landuse", typ: geomPolygon, minZoom: sizeZoom(box, from), parts: rings, tags: map[string]any{"kind": kind}})
	}
	if kind, z := areaLabel(t, box); kind != "" {
		c.add(vfeat{layer: "misc", typ: geomPoint, minZoom: z, parts: [][]wpt{{labelPoint(rings)}},
			tags: map[string]any{"kind": "name", "of": kind, "name": t.get("name")}})
	}
	// Место контуром — точка подписи, если такой точки с тем же именем
	// внутри ещё нет.
	if kind, detail, z := placeKind(t); kind != "" && t.get("name") != "" {
		name := t.get("name")
		for _, p := range c.places[name] {
			if p.X >= box[0] && p.X <= box[2] && p.Y >= box[1] && p.Y <= box[3] {
				return
			}
		}
		c.add(vfeat{layer: "places", typ: geomPoint, minZoom: z, parts: [][]wpt{{labelPoint(rings)}}, tags: map[string]any{
			"name": name, "kind": kind, "kind_detail": detail, "min_zoom": int64(z), "population_rank": populationRank(t),
		}})
	}
}

// relation — мультиполигон или граница.
func (c *osmConverter) relation(id int64, ms []osmMember, t osmTags) {
	c.cur = relKey(id)
	area, border := relWanted(t)
	if border {
		lvl := t.get("admin_level")
		for _, m := range ms {
			w := c.members[m.id]
			// Граница по морю — линия в воде, на карте лишняя.
			if m.typ != memberWay || w == nil || len(w.pts) < 2 || c.sea[m.id] {
				continue
			}
			tags := c.intern(map[string]any{"kind": "region", "admin_level": lvl})
			// Общая линия нескольких границ — одна, у самой крупной.
			if i, ok := c.border[m.id]; ok {
				if f := &c.feats[i]; borderLevels[lvl] < borderLevels[f.tags["admin_level"].(string)] {
					f.tags = tags
				}
				continue
			}
			c.border[m.id] = len(c.feats)
			c.add(vfeat{layer: "boundaries", typ: geomLine, minZoom: borderZoom(lvl), src: wayKey(m.id), parts: [][]wpt{w.pts}, tags: tags})
		}
	}
	if !area {
		return
	}
	var outer, inner []*member
	for _, m := range ms {
		w := c.members[m.id]
		if m.typ != memberWay || w == nil || len(w.pts) < 2 {
			continue
		}
		if m.role == "inner" {
			inner = append(inner, w)
		} else if m.role == "outer" || m.role == "" {
			outer = append(outer, w)
		}
	}
	outs, ins := joinRings(outer), joinRings(inner)
	if len(outs) == 0 {
		return
	}
	// Дыра — к тому внешнему кольцу, в котором она лежит.
	holes := make([][][]wpt, len(outs))
	for _, h := range ins {
		for i, o := range outs {
			if inRing(h[0], o) {
				holes[i] = append(holes[i], orient(h, false))
				break
			}
		}
	}
	var rings [][]wpt
	for i, o := range outs {
		rings = append(rings, orient(o, true))
		rings = append(rings, holes[i]...)
	}
	c.area(rings, t)
}

// joinRings — замкнутые кольца из кусков: кусок продолжается тем, что
// начинается или кончается в его конце. Незамкнувшееся (у большого
// контура, обрезанного краем выгрузки, части нет) замыкается closeOpen.
func joinRings(ws []*member) [][]wpt {
	rings, open := joinExact(ws)
	return append(rings, closeOpen(open)...)
}

// closeOpen — оборванные куски в кольца: конец куска соединяется прямой с
// ближайшим концом другого куска или со своим началом. Обрывы — за краем
// выгрузки, поэтому прямые проходят в основном снаружи области.
func closeOpen(open [][]wpt) [][]wpt {
	var out [][]wpt
	used := make([]bool, len(open))
	d := func(a, b wpt) float64 { return math.Hypot(a.X-b.X, a.Y-b.Y) }
	for i := range open {
		if used[i] {
			continue
		}
		used[i] = true
		ring := append([]wpt(nil), open[i]...)
		for {
			end := ring[len(ring)-1]
			best, bestD, rev := -1, d(end, ring[0]), false
			for j := range open {
				if used[j] {
					continue
				}
				if v := d(end, open[j][0]); v < bestD {
					best, bestD, rev = j, v, false
				}
				if v := d(end, open[j][len(open[j])-1]); v < bestD {
					best, bestD, rev = j, v, true
				}
			}
			if best < 0 {
				break // ближе всего своё начало — замкнуть
			}
			used[best] = true
			n := open[best]
			if rev {
				for k := len(n) - 1; k >= 0; k-- {
					ring = append(ring, n[k])
				}
			} else {
				ring = append(ring, n...)
			}
		}
		ring = append(ring, ring[0])
		if len(ring) >= 4 {
			out = append(out, ring)
		}
	}
	return out
}

// joinExact — кольца из кусков по общим узлам и оставшиеся открытыми куски.
func joinExact(ws []*member) (rings, open [][]wpt) {
	used := make([]bool, len(ws))
	ends := map[int64][]int{}
	for i, w := range ws {
		ends[w.first] = append(ends[w.first], i)
		ends[w.last] = append(ends[w.last], i)
	}
	for i, w := range ws {
		if used[i] {
			continue
		}
		used[i] = true
		ring := append([]wpt(nil), w.pts...)
		first, last := w.first, w.last
		for first != last {
			next := -1
			for _, j := range ends[last] {
				if !used[j] {
					next = j
					break
				}
			}
			if next < 0 {
				break
			}
			used[next] = true
			n := ws[next]
			if n.first == last {
				ring = append(ring, n.pts[1:]...)
				last = n.last
			} else {
				for k := len(n.pts) - 2; k >= 0; k-- {
					ring = append(ring, n.pts[k])
				}
				last = n.first
			}
		}
		switch {
		case first == last && len(ring) >= 4:
			rings = append(rings, ring)
		case first != last:
			open = append(open, ring)
		}
	}
	return rings, open
}

// ringArea — площадь кольца со знаком (y вниз: по часовой — больше нуля).
func ringArea(r []wpt) float64 {
	if len(r) == 0 {
		return 0
	}
	o := r[0] // от первой точки: иначе у маленьких колец теряется точность
	var a float64
	for i := 0; i+1 < len(r); i++ {
		a += (r[i].X-o.X)*(r[i+1].Y-o.Y) - (r[i+1].X-o.X)*(r[i].Y-o.Y)
	}
	return a / 2
}

// orient — кольцо в нужную сторону: внешнее (outer) — по часовой стрелке
// на экране, дыра — против; так их требует MVT и так дыры вычитаются.
func orient(r []wpt, outer bool) []wpt {
	if (ringArea(r) > 0) != outer {
		out := make([]wpt, len(r))
		for i, p := range r {
			out[len(r)-1-i] = p
		}
		return out
	}
	return r
}

// inRing — точка внутри кольца (чёт-нечет).
func inRing(p wpt, r []wpt) bool {
	in := false
	for i := 0; i+1 < len(r); i++ {
		a, b := r[i], r[i+1]
		if (a.Y > p.Y) != (b.Y > p.Y) && p.X < a.X+(p.Y-a.Y)*(b.X-a.X)/(b.Y-a.Y) {
			in = !in
		}
	}
	return in
}

// labelPoint — точка подписи контура: середина самого широкого отрезка
// внутри него на нескольких высотах вокруг середины по площади.
func labelPoint(rings [][]wpt) wpt {
	// Середина по площади — по самому большому кольцу.
	big, bigA := rings[0], 0.0
	for _, r := range rings {
		if a := math.Abs(ringArea(r)); a > bigA {
			big, bigA = r, a
		}
	}
	// Координаты — от первой точки кольца: в долях мира дом — около 1e-7,
	// и от начала мира произведения теряют всю точность (точка улетает).
	o := big[0]
	var cx, cy, a float64
	for i := 0; i+1 < len(big); i++ {
		px, py, qx, qy := big[i].X-o.X, big[i].Y-o.Y, big[i+1].X-o.X, big[i+1].Y-o.Y
		k := px*qy - qx*py
		cx, cy, a = cx+(px+qx)*k, cy+(py+qy)*k, a+k
	}
	box := bound([][]wpt{big})
	if a == 0 {
		return wpt{(box[0] + box[2]) / 2, (box[1] + box[3]) / 2}
	}
	c := wpt{o.X + cx/(3*a), o.Y + cy/(3*a)}
	best, bestW := c, -1.0
	for _, f := range []float64{0, -0.1, 0.1, -0.2, 0.2, -0.3, 0.3} {
		y := c.Y + f*(box[3]-box[1])
		var xs []float64
		for _, r := range rings {
			for i := 0; i+1 < len(r); i++ {
				p, q := r[i], r[i+1]
				if (p.Y > y) != (q.Y > y) {
					xs = append(xs, p.X+(y-p.Y)*(q.X-p.X)/(q.Y-p.Y))
				}
			}
		}
		sort.Float64s(xs)
		for i := 0; i+1 < len(xs); i += 2 {
			if w := xs[i+1] - xs[i]; w > bestW*1.2 { // середину предпочитаем, если не сильно у́же
				best, bestW = wpt{(xs[i] + xs[i+1]) / 2, y}, w
			}
		}
	}
	return best
}
