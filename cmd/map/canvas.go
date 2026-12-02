package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode"
)

// Холсты — то, что нарисовано поверх карты. Холст — папка
// $XDG_DATA_HOME/magicos/map/canvases/<имя>/:
//   - canvas.geojson — объекты, координаты в градусах (GeoJSON, чтобы
//     холст открывался и в других картах), стиль — в properties;
//   - images/ — копии картинок точек.
//
// Сохранение — после каждого изменения (автосохранение), атомарно:
// временный файл рядом, потом переименование (writeFile).

const (
	CanvasesDir = "magicos/map/canvases"
	CanvasFile  = "canvas.geojson"
	CanvasMax   = 40 // длина имени холста, в знаках
)

// Виды объектов.
const (
	kindPoint = "point"
	kindLine  = "line"
	kindZone  = "zone"
	kindText  = "text" // надпись на карте: в точке, без значка
)

// lonLat — точка в градусах: долгота, широта (порядок GeoJSON).
type lonLat [2]float64

// object — объект холста. Геометрия по виду: у точки и текста — pts[0], у
// линии — pts, у зоны — parts (части; у части первое кольцо — внешнее,
// остальные — дыры; кольца не замкнуты: первая точка не повторяется).
// Name — имя в списке objects (на карте его нет); Label — подпись на
// карте: у точки — под значком, у текста — сама надпись.
type object struct {
	ID    int
	Kind  string
	Name  string
	Label string
	Group string // путь группы «a/b»; "" — без группы
	Pts   []lonLat
	Parts [][][]lonLat
	Style objStyle
	Image string // файл картинки точки в images/; "" — нет
	Rev   int    // ревизия: растёт с каждым изменением объекта (в файл не идёт; слой — objlayer.go)
}

// objStyle — как объект нарисован: цвет из палитры рисования, линия,
// заливка и штриховка зоны.
type objStyle struct {
	Color string // имя цвета палитры рисования; "" — первый
	Line  string // solid · dashed · dotted
	Fill  int    // заливка зоны: непрозрачность, %; 0 — без заливки
	Hatch bool   // штриховка пунктиром внутри зоны

	// Точка: текст (Label) и картинка.
	TextPos   string // bottom (""), top, center — вместо значка
	TextColor string // "" — как у точки
	TextSize  int    // 0 — как подписи карты; иначе высота на местности, м
	ImgPos    string // center (""; вместо значка), top, bottom
	ImgSize   int    // 0 — обычная миниатюра; иначе сторона на местности, м
}

// canvas — открытый холст.
type canvas struct {
	name    string
	objs    []object
	groups  []string // группы, в том числе пустые
	nextID  int
	nextRev int // последняя выданная ревизия объекта
}

// canvasesRoot — папка холстов.
func canvasesRoot() string { return filepath.Join(dataDir(), CanvasesDir) }

// canvasPath — файл холста name.
func canvasPath(name string) string { return filepath.Join(canvasesRoot(), name, CanvasFile) }

// checkCanvasName — имя годится для папки: не пустое, без «/» и
// управляющих знаков, не «.» и не «..», не длиннее CanvasMax.
func checkCanvasName(name string) error {
	switch {
	case strings.TrimSpace(name) == "":
		return errors.New("empty name")
	case name == "." || name == "..", strings.ContainsAny(name, `/\`):
		return errors.New("bad name")
	case len([]rune(name)) > CanvasMax:
		return errors.New("name too long")
	case strings.HasPrefix(name, "."):
		return errors.New("bad name")
	}
	for _, r := range name {
		if unicode.IsControl(r) {
			return errors.New("bad name")
		}
	}
	return nil
}

// listCanvases — имена холстов по алфавиту.
func listCanvases() ([]string, error) {
	es, err := os.ReadDir(canvasesRoot())
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range es {
		if e.IsDir() && checkCanvasName(e.Name()) == nil {
			if _, err := os.Stat(filepath.Join(canvasesRoot(), e.Name(), CanvasFile)); err == nil {
				out = append(out, e.Name())
			}
		}
	}
	sort.Strings(out)
	return out, nil
}

// canvasExists — холст name уже есть.
func canvasExists(name string) bool {
	_, err := os.Stat(canvasPath(name))
	return err == nil
}

// GeoJSON холста.
type geoCollection struct {
	Type     string       `json:"type"`
	Features []geoFeature `json:"features"`
	MagicOS  *geoMeta     `json:"magicos,omitempty"` // своё: группы (в том числе пустые)
}

type geoMeta struct {
	Groups []string `json:"groups,omitempty"`
}

type geoFeature struct {
	Type       string      `json:"type"`
	Geometry   geoGeometry `json:"geometry"`
	Properties geoProps    `json:"properties"`
}

type geoGeometry struct {
	Type        string          `json:"type"`
	Coordinates json.RawMessage `json:"coordinates"`
}

type geoProps struct {
	ID    int             `json:"id"`
	Kind  string          `json:"kind,omitempty"` // text — надпись (геометрия — Point)
	Name  string          `json:"name,omitempty"`
	Label string          `json:"label,omitempty"`
	Group string          `json:"group,omitempty"`
	Color string          `json:"color,omitempty"`
	Line  string          `json:"line,omitempty"`
	Fill  json.RawMessage `json:"fill,omitempty"` // число, % (раньше — true: 25 %)
	Hatch bool            `json:"hatch,omitempty"`
	Image string          `json:"image,omitempty"`

	TextPos   string `json:"textPos,omitempty"`
	TextColor string `json:"textColor,omitempty"`
	TextSize  int    `json:"textSize,omitempty"` // м
	ImgPos    string `json:"imagePos,omitempty"`
	ImgSize   int    `json:"imageSize,omitempty"` // м

	ShowName bool `json:"showName,omitempty"` // старое: имя точки на карте — теперь Label
}

// closed — кольцо зоны для GeoJSON: замкнутое (первая точка в конце).
func closed(r []lonLat) []lonLat {
	if len(r) == 0 {
		return r
	}
	return append(append([]lonLat(nil), r...), r[0])
}

// open — кольцо из GeoJSON: без повтора первой точки в конце.
func open(r []lonLat) []lonLat {
	if n := len(r); n > 1 && r[0] == r[n-1] {
		return r[:n-1]
	}
	return r
}

// marshal — холст в GeoJSON.
func (c *canvas) marshal() ([]byte, error) {
	fc := geoCollection{Type: "FeatureCollection", Features: []geoFeature{}}
	if len(c.groups) > 0 {
		fc.MagicOS = &geoMeta{Groups: c.groups}
	}
	for _, o := range c.objs {
		var g geoGeometry
		var coords any
		switch o.Kind {
		case kindPoint, kindText:
			g.Type, coords = "Point", o.Pts[0]
		case kindLine:
			g.Type, coords = "LineString", o.Pts
		case kindZone:
			parts := make([][][]lonLat, len(o.Parts))
			for i, p := range o.Parts {
				parts[i] = make([][]lonLat, len(p))
				for j, r := range p {
					parts[i][j] = closed(r)
				}
			}
			g.Type, coords = "MultiPolygon", parts
		default:
			return nil, fmt.Errorf("object %d: kind %q", o.ID, o.Kind)
		}
		b, err := json.Marshal(coords)
		if err != nil {
			return nil, err
		}
		g.Coordinates = b
		s := o.Style
		p := geoProps{ID: o.ID, Name: o.Name, Label: o.Label, Group: o.Group,
			Color: s.Color, Line: s.Line, Hatch: s.Hatch, Image: o.Image,
			TextPos: s.TextPos, TextColor: s.TextColor, TextSize: s.TextSize, ImgPos: s.ImgPos, ImgSize: s.ImgSize}
		if o.Kind == kindText {
			p.Kind = kindText
		}
		if s.Fill > 0 {
			p.Fill = json.RawMessage(fmt.Sprint(s.Fill))
		}
		fc.Features = append(fc.Features, geoFeature{Type: "Feature", Geometry: g, Properties: p})
	}
	return json.Marshal(fc) // компактно: с отступами каждая координата — своя строка
}

// parseCanvas — холст name из GeoJSON. Чужие файлы тоже читаются:
// Polygon — зона из одной части, MultiLineString — линии по частям, без
// id — номера по порядку.
func parseCanvas(name string, b []byte) (*canvas, error) {
	var fc geoCollection
	if err := json.Unmarshal(b, &fc); err != nil {
		return nil, errors.New("not GeoJSON")
	}
	c := &canvas{name: name}
	if fc.MagicOS != nil {
		c.groups = fc.MagicOS.Groups
	}
	seen := map[int]bool{}
	for _, f := range fc.Features {
		p := f.Properties
		o := object{ID: p.ID, Name: p.Name, Label: p.Label, Group: p.Group, Image: p.Image,
			Style: objStyle{Color: p.Color, Line: p.Line, Fill: fillPercent(p.Fill), Hatch: p.Hatch,
				TextPos: p.TextPos, TextColor: p.TextColor, TextSize: p.TextSize, ImgPos: p.ImgPos, ImgSize: p.ImgSize}}
		var err error
		switch f.Geometry.Type {
		case "Point":
			var pt lonLat
			err = json.Unmarshal(f.Geometry.Coordinates, &pt)
			o.Kind, o.Pts = kindPoint, []lonLat{pt}
			if p.Kind == kindText { // прежний «текст» — точка с текстом вместо значка
				o.Style.TextPos = "center"
			}
			if p.ShowName && o.Label == "" && o.Kind == kindPoint { // старое «имя на карте»
				o.Label = o.Name
			}
		case "LineString":
			o.Kind = kindLine
			err = json.Unmarshal(f.Geometry.Coordinates, &o.Pts)
		case "Polygon":
			var rings [][]lonLat
			err = json.Unmarshal(f.Geometry.Coordinates, &rings)
			o.Kind, o.Parts = kindZone, [][][]lonLat{rings}
		case "MultiPolygon":
			o.Kind = kindZone
			err = json.Unmarshal(f.Geometry.Coordinates, &o.Parts)
		default:
			continue // чужое (MultiPoint, MultiLineString…) — пока пропускаем
		}
		if err != nil {
			return nil, fmt.Errorf("feature %d: bad coordinates", len(c.objs)+1)
		}
		for i := range o.Parts {
			for j := range o.Parts[i] {
				o.Parts[i][j] = open(o.Parts[i][j])
			}
		}
		if o.ID <= 0 || seen[o.ID] {
			o.ID = 0 // номер — ниже, после всех своих
		}
		seen[o.ID] = true
		c.objs = append(c.objs, o)
	}
	for _, o := range c.objs {
		c.nextID = max(c.nextID, o.ID)
	}
	for i := range c.objs {
		if c.objs[i].ID == 0 {
			c.nextID++
			c.objs[i].ID = c.nextID
		}
	}
	return c, nil
}

// FillDefault — заливка зоны, если в файле она просто «да» (true).
const FillDefault = 25

// fillPercent — заливка из файла: число (%), true — FillDefault.
func fillPercent(raw json.RawMessage) int {
	var n float64
	if json.Unmarshal(raw, &n) == nil {
		return min(max(int(n), 0), 100)
	}
	var b bool
	if json.Unmarshal(raw, &b) == nil && b {
		return FillDefault
	}
	return 0
}

// loadCanvas — холст name с диска.
func loadCanvas(name string) (*canvas, error) {
	b, err := os.ReadFile(canvasPath(name))
	if err != nil {
		return nil, err
	}
	return parseCanvas(name, b)
}

// save — холст на диск (атомарно).
func (c *canvas) save() error {
	b, err := c.marshal()
	if err != nil {
		return err
	}
	return writeFile(canvasPath(c.name), append(b, '\n'))
}

// newCanvas — пустой холст name на диске; такой уже есть — ошибка.
func newCanvas(name string) (*canvas, error) {
	if err := checkCanvasName(name); err != nil {
		return nil, err
	}
	if canvasExists(name) {
		return nil, errors.New("already exists")
	}
	c := &canvas{name: name}
	return c, c.save()
}

// renameCanvas — папка холста from становится to.
func renameCanvas(from, to string) error {
	if err := checkCanvasName(to); err != nil {
		return err
	}
	if from == to {
		return nil
	}
	if canvasExists(to) {
		return errors.New("already exists")
	}
	return os.Rename(filepath.Join(canvasesRoot(), from), filepath.Join(canvasesRoot(), to))
}

// duplicateCanvas — копия холста name (с картинками) под свободным именем
// «name copy», «name copy 2»…; возвращает имя копии.
func duplicateCanvas(name string) (string, error) {
	to := ""
	for i := 1; ; i++ {
		suffix := " copy"
		if i > 1 {
			suffix = fmt.Sprintf(" copy %d", i)
		}
		base := []rune(name)
		base = base[:min(len(base), CanvasMax-len([]rune(suffix)))]
		to = string(base) + suffix
		if !canvasExists(to) {
			break
		}
	}
	src, dst := filepath.Join(canvasesRoot(), name), filepath.Join(canvasesRoot(), to)
	err := filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		if !d.Type().IsRegular() {
			return nil // ссылки и прочее не копируем
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return writeFile(target, b)
	})
	if err != nil {
		os.RemoveAll(dst)
		return "", err
	}
	return to, nil
}

// deleteCanvas — папка холста name целиком.
func deleteCanvas(name string) error {
	if checkCanvasName(name) != nil {
		return errors.New("bad name")
	}
	return os.RemoveAll(filepath.Join(canvasesRoot(), name))
}
