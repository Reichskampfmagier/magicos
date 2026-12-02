package main

import (
	"fmt"
	"math"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"magicos/internal/theme"
)

// Меню F — свойства выделенных объектов (пока фокус — на панели objects).
// Выделено несколько — только настройки, общие для всех (все одного вида
// — все его настройки); разные значения — «mixed», изменение — всем сразу,
// одним шагом отмены. Как все меню настроек, после выбора не закрывается;
// закрывает Esc. U — и в открытом меню.
//
// Пункты трёх видов:
//   - поле (text, name, label) — буква или Enter: ввод прямо в строке,
//     Enter — готово, пустое — убрать;
//   - переключатель (hatch) — буква или Enter;
//   - значение с вариантами (group, color, line, fill) — буква ставит
//     курсор на строку, ←→ меняют значение.
// vertices — правка вершин (только у одного объекта).
//
// name — имя в списке objects; label — подпись точки на карте (под
// значком); text — надпись текста. У линий и зон подписи на карте нет.

// lineTypes — типы линии по порядку.
var lineTypes = []string{"solid", "dashed", "dotted"}

// fillSteps — заливка зоны: 0 — без неё, дальше непрозрачность, %.
var fillSteps = []int{0, 15, 25, 40, 60, 80}

// Виды пунктов меню F.
const (
	propField = iota
	propToggle
	propChoice
	propAction // действие: меню закрывается
)

// propItem — пункт меню F: буква, имя, вид; sep — разделитель.
type propItem struct {
	key, name string
	kind      int
	sep       bool
}

var (
	pName      = propItem{key: "n", name: "name", kind: propField}
	pGroup     = propItem{key: "g", name: "group", kind: propChoice}
	pPoints    = propItem{key: "p", name: "points", kind: propAction}
	pColor     = propItem{key: "c", name: "color", kind: propChoice}
	pLine      = propItem{key: "l", name: "line", kind: propChoice}
	pFill      = propItem{key: "f", name: "fill", kind: propChoice}
	pHatch     = propItem{key: "t", name: "hatch", kind: propToggle}
	pText      = propItem{key: "t", name: "text", kind: propField}
	pTextPos   = propItem{key: "o", name: "text position", kind: propChoice}
	pTextColor = propItem{key: "k", name: "text color", kind: propChoice}
	pTextScale = propItem{key: "e", name: "text scale", kind: propChoice}
	pTextSize  = propItem{key: "s", name: "text size", kind: propChoice}
	pImage     = propItem{key: "i", name: "image", kind: propField}
	pImgPos    = propItem{key: "m", name: "image position", kind: propChoice}
	pImgScale  = propItem{key: "b", name: "image scale", kind: propChoice}
	pImgSize   = propItem{key: "z", name: "image size", kind: propChoice}
	pOpen      = propItem{key: "v", name: "open", kind: propAction}     // картинка — на месте карты
	pSubtract  = propItem{key: "s", name: "subtract", kind: propAction} // зона минус зона (subtract.go)
	pSep       = propItem{sep: true}
)

// propLayouts — меню F по видам: сначала общее (имя, группа, точки), за
// чертой — вид объекта; у точки — ещё и картинка.
var propLayouts = map[string][]propItem{
	kindZone:  {pName, pGroup, pPoints, pSubtract, pSep, pColor, pLine, pFill, pHatch},
	kindLine:  {pName, pGroup, pPoints, pSep, pColor, pLine},
	kindPoint: {pName, pGroup, pPoints, pSep, pText, pColor, pTextPos, pTextColor, pTextScale, pTextSize, pSep, pImage, pImgPos, pImgScale, pImgSize, pOpen},
}

// Варианты значений.
var (
	textPositions = []string{"bottom", "top", "center"}
	imgPositions  = []string{"center", "top", "bottom"}
	// Размер — два пункта: масштаб (screen — на экране, не меняется с
	// зумом; map — на местности, растёт с картой) и сам размер. В стиле —
	// одно число: 0 — standard (×1 на экране), < 0 — ×N на экране, > 0 —
	// метры.
	sizeScales  = []string{"screen", "map"}
	textScreens = []int{0, -2, -3, -4, -6}
	imgScreens  = []int{0, -2, -3, -4, -6, -8}
	mapSizes    = []int{10, 20, 50, 100, 200, 500, 1e3, 2e3, 5e3, 1e4, 2e4, 5e4, 1e5, 2e5, 5e5, 1e6, 2e6} // м, до 2000 km: видно и на карте стран
)

// sizeScale — масштаб размера size: screen или map.
func sizeScale(size int) string {
	if size > 0 {
		return "map"
	}
	return "screen"
}

// sizesFor — варианты размера в масштабе размера size.
func sizesFor(size int, screens []int) []int {
	if size > 0 {
		return mapSizes
	}
	return screens
}

// nearestSize — из вариантов sizes ближайший к px пикселям (pxOf — сколько
// пикселей у варианта), по отношению, а не по разнице.
func nearestSize(sizes []int, px float64, pxOf func(int) float64) int {
	best, bd := sizes[0], math.Inf(1)
	for _, v := range sizes {
		if d := math.Abs(math.Log(max(pxOf(v), 1e-9) / max(px, 1e-9))); d < bd {
			best, bd = v, d
		}
	}
	return best
}

// sizeName — размер для меню: ×N или метры.
func sizeName(m int) string {
	switch {
	case m <= 0:
		return fmt.Sprintf("×%d", max(-m, 1))
	case m >= 1000 && m%1000 == 0:
		return fmt.Sprintf("%d km", m/1000)
	}
	return fmt.Sprintf("%d m", m)
}

// propsUI — меню F: поле ввода.
type propsUI struct {
	editing bool
	text    []rune
	picked  time.Time
	options []string // варианты пути (Tab)
}

// NameMax — длина имени, подписи и текста, в знаках.
const NameMax = 60

// mixed — у выделенных разные значения.
const mixed = "mixed"

// selected — выбранный объект (курсор); false — нет.
func (m model) selected() (object, int, bool) {
	i := m.objIndex(m.sel)
	if i < 0 {
		return object{}, -1, false
	}
	return m.cv.objs[i], i, true
}

// propTargets — объекты, которые правит меню F: выделенные.
func (m model) propTargets() []object {
	if m.cv == nil {
		return nil
	}
	return m.selObjects()
}

// propsFor — пункты меню F, общие для всех объектов objs (по порядку
// первого); points и open — только у одного; разделители — между
// оставшимися.
func propsFor(objs []object) []propItem {
	if len(objs) == 0 {
		return nil
	}
	var out []propItem
	for _, it := range propLayouts[objs[0].Kind] {
		if it.sep {
			if len(out) > 0 && !out[len(out)-1].sep {
				out = append(out, it)
			}
			continue
		}
		if it.kind == propAction && len(objs) != 1 || it == pOpen && objs[0].Image == "" {
			continue
		}
		all := true
		for _, o := range objs[1:] {
			has := false
			for _, x := range propLayouts[o.Kind] {
				if x.name == it.name {
					has = true
				}
			}
			all = all && has
		}
		if all {
			out = append(out, it)
		}
	}
	for len(out) > 0 && out[len(out)-1].sep {
		out = out[:len(out)-1]
	}
	return out
}

// openProps — меню F у выделенных; не выделено ничего — ничего.
func (m model) openProps() model {
	if len(m.shownSels()) == 0 {
		return m
	}
	return m.openMenu(menuProps)
}

// setProp — все выделенные, изменённые change: одна правка в истории.
func (m model) setProp(change func(*object)) (model, tea.Cmd) {
	objs := m.propTargets()
	if len(objs) == 0 {
		return m, nil
	}
	c := *m.cv
	var ch []objChange
	for _, o := range objs {
		before, after := o, o
		change(&after)
		if after.Name == before.Name && after.Label == before.Label && after.Style == before.Style && after.Group == before.Group && after.Image == before.Image {
			continue
		}
		c.nextRev++
		after.Rev = c.nextRev
		ch = append(ch, objChange{before: &before, after: &after, at: indexOf(c.objs, o.ID)})
	}
	if len(ch) == 0 {
		return m, nil
	}
	m.cv = &c
	return m.commit(ch, m.sel)
}

// stepIn — значение на d шагов от cur в values; по краям — упор; cur нет
// в списке — первое.
func stepIn[T comparable](values []T, cur T, d int) T {
	for i, v := range values {
		if v == cur {
			return values[min(max(i+d, 0), len(values)-1)]
		}
	}
	return values[0]
}

// fieldOf — значение поля пункта name у объекта o.
func fieldOf(o object, name string) string {
	switch name {
	case "name":
		return o.Name
	case "text":
		return o.Label
	case "image":
		return o.Image
	}
	return ""
}

// common — значение f у всех objs; разные — false.
func common[T comparable](objs []object, f func(object) T) (T, bool) {
	var v T
	for i, o := range objs {
		if i == 0 {
			v = f(o)
		} else if f(o) != v {
			return v, false
		}
	}
	return v, len(objs) > 0
}

// propsKey — клавиша в меню F; false — пусть обработает общее меню (↑↓,
// Esc).
func (m model) propsKey(msg tea.KeyPressMsg, k string) (model, tea.Cmd, bool) {
	objs := m.propTargets()
	if len(objs) == 0 {
		m.menu = menuNone
		return m, nil, false
	}
	items := propsFor(objs)
	m.menuSel = min(m.menuSel, max(len(items)-1, 0))
	if len(items) > 0 && items[m.menuSel].sep {
		m.menuSel++
	}
	u := &m.pr
	if u.editing {
		switch k {
		case "tab": // путь картинки — дописать по диску
			if items[m.menuSel].name == "image" {
				t, opts := completePath(string(u.text))
				u.text, u.options = []rune(t), opts
			}
			return m, nil, true
		case "enter":
			u.editing, u.options = false, nil
			v, name := string(u.text), items[m.menuSel].name
			if name == "image" {
				if v == "" { // пустое — без картинки
					mm, cmd := m.setProp(func(x *object) { x.Image = "" })
					return mm, cmd, true
				}
				if fieldOf(objs[0], "image") == v && len(objs) == 1 {
					return m, nil, true // не меняли
				}
				file, err := importImage(m.cv.name, v)
				if err != nil {
					m.err = "image: " + err.Error()
					return m, nil, true
				}
				mm, cmd := m.setProp(func(x *object) { x.Image = file })
				return mm, cmd, true
			}
			mm, cmd := m.setProp(func(x *object) {
				if name == "name" {
					x.Name = v
				} else {
					x.Label = v
				}
			})
			return mm, cmd, true
		case "esc":
			u.editing, u.options = false, nil
			return m, nil, true
		}
		limit := NameMax
		if items[m.menuSel].name == "image" {
			limit = 4096 // путь
		}
		if t, ok := theme.EditText(msg, u.text, limit); ok {
			u.text, u.options = t, nil
		}
		return m, nil, true // в поле — только поле
	}
	switch k { // отмена — и при открытом меню: видно, что вернулось
	case "u":
		mm, cmd := m.undo(true)
		return mm, cmd, true
	case "shift+u":
		mm, cmd := m.undo(false)
		return mm, cmd, true
	case "left", "right":
		d := 1
		if k == "left" {
			d = -1
		}
		mm, cmd := m.stepProp(objs, items[m.menuSel], d)
		return mm, cmd, true
	}
	i := -1
	for j, it := range items {
		if !it.sep && (k == it.key || k == "shift+"+it.key) {
			i = j
		}
	}
	if k == "enter" {
		i = m.menuSel
	}
	if i < 0 {
		return m, nil, false
	}
	m.menuSel = i
	switch it := items[i]; it.kind {
	case propField:
		v, _ := common(objs, func(o object) string { return fieldOf(o, it.name) })
		u.editing, u.picked, u.text = true, time.Now(), []rune(v)
		return m, m.keepPulsing(), true
	case propToggle: // разные — всем «вкл»
		on, same := common(objs, func(o object) bool { return o.Style.Hatch })
		mm, cmd := m.setProp(func(x *object) { x.Style.Hatch = !(on && same) })
		return mm, cmd, true
	case propAction:
		switch it.name {
		case "open":
			return m.openView(), nil, true
		case "subtract":
			return m.startSubtract(), nil, true
		}
		return m.startVertexMode(), nil, true
	}
	return m, nil, true // значение с вариантами — только курсор: меняют ←→
}

// stepProp — значение пункта it на d шагов (←→) — всем; от значения
// первого.
func (m model) stepProp(objs []object, it propItem, d int) (model, tea.Cmd) {
	o := objs[0]
	switch it.name {
	case "group":
		groups := append([]string{""}, m.cv.allGroups()...)
		g := stepIn(groups, o.Group, d)
		return m.setProp(func(x *object) { x.Group = g })
	case "color":
		var names []string
		for _, c := range m.st.Map.Draw {
			names = append(names, c.Name)
		}
		cur := o.Style.Color
		if cur == "" && len(names) > 0 {
			cur = names[0]
		}
		c := stepIn(names, cur, d)
		return m.setProp(func(x *object) { x.Style.Color = c })
	case "line":
		cur := o.Style.Line
		if cur == "" {
			cur = "solid"
		}
		l := stepIn(lineTypes, cur, d)
		return m.setProp(func(x *object) { x.Style.Line = l })
	case "fill":
		f := stepIn(fillSteps, nearestFill(o.Style.Fill), d)
		return m.setProp(func(x *object) { x.Style.Fill = f })
	case "text position":
		v := stepIn(textPositions, or(o.Style.TextPos, "bottom"), d)
		return m.setProp(func(x *object) { x.Style.TextPos = v })
	case "text color": // "" — как у точки
		names := []string{""}
		for _, c := range m.st.Map.Draw {
			names = append(names, c.Name)
		}
		v := stepIn(names, o.Style.TextColor, d)
		return m.setProp(func(x *object) { x.Style.TextColor = v })
	case "text scale", "image scale":
		img := it.name == "image scale"
		cur := o.Style.TextSize
		if img {
			cur = o.Style.ImgSize
		}
		if stepIn(sizeScales, sizeScale(cur), d) == sizeScale(cur) {
			return m, nil
		}
		v := m.rescale(o, cur, img)
		if img {
			return m.setProp(func(x *object) { x.Style.ImgSize = v })
		}
		return m.setProp(func(x *object) { x.Style.TextSize = v })
	case "text size":
		v := stepIn(sizesFor(o.Style.TextSize, textScreens), o.Style.TextSize, d)
		return m.setProp(func(x *object) { x.Style.TextSize = v })
	case "image position":
		v := stepIn(imgPositions, or(o.Style.ImgPos, "center"), d)
		return m.setProp(func(x *object) { x.Style.ImgPos = v })
	case "image size":
		v := stepIn(sizesFor(o.Style.ImgSize, imgScreens), o.Style.ImgSize, d)
		return m.setProp(func(x *object) { x.Style.ImgSize = v })
	}
	return m, nil
}

// rescale — размер cur точки o (картинки — img, иначе текста) в другом
// масштабе: на экране сейчас — того же размера, что был, из вариантов.
func (m model) rescale(o object, cur int, img bool) int {
	scale := float64(max(m.gfx.ch, 18)) / 18
	lat, z := 0.0, m.view.Zoom
	if len(o.Pts) > 0 {
		lat = o.Pts[0][1]
	}
	pxOf := func(size int) float64 { // сколько пикселей на экране у размера
		if img {
			return float64(imageSide(objStyle{ImgSize: size}, scale, lat, z))
		}
		if size == 0 {
			return labelPx(scale)
		}
		return textPx(objStyle{TextSize: size}, scale, lat, z)
	}
	px := pxOf(cur)
	if cur > 0 { // map → screen
		if img {
			return nearestSize(imgScreens, px, pxOf)
		}
		return nearestSize(textScreens, px, pxOf)
	}
	// screen → map: точный размер в метрах — от него ближайший вариант.
	return nearestSize(mapSizes, px, func(size int) float64 { return metersAt(size, lat, z) })
}

// or — s, а пустое — def.
func or(s, def string) string {
	if s == "" {
		return def
	}
	return s
}

// nearestFill — ближайшее к pct положение заливки.
func nearestFill(pct int) int {
	best := fillSteps[0]
	for _, f := range fillSteps {
		if abs(f-pct) < abs(best-pct) {
			best = f
		}
	}
	return best
}

func abs(v int) int { return max(v, -v) }

// propsMenuItems — пункты меню F: значения выделенных (разные — mixed); у
// значения с вариантами под курсором — стрелки.
func (m model) propsMenuItems() []menuItem {
	objs := m.propTargets()
	items := propsFor(objs)
	out := make([]menuItem, len(items))
	for i, it := range items {
		if it.sep {
			out[i] = menuItem{sep: true}
			continue
		}
		mi := menuItem{key: it.key, name: it.name, on: true}
		text := func(f func(object) string, empty string) {
			v, same := common(objs, f)
			switch {
			case !same:
				mi.note = mixed
			case v == "":
				mi.note, mi.on = empty, false
			default:
				mi.note = v
			}
		}
		switch it.name {
		case "name", "text", "image":
			text(func(o object) string { return fieldOf(o, it.name) }, "—")
		case "text position":
			text(func(o object) string { return or(o.Style.TextPos, "bottom") }, "")
		case "image position":
			text(func(o object) string { return or(o.Style.ImgPos, "center") }, "")
		case "text color":
			text(func(o object) string { return or(o.Style.TextColor, "as point") }, "")
			if mi.note != mixed && mi.note != "as point" {
				mi.noteFg = drawColor(m.st.Map, mi.note)
			}
		case "text scale":
			text(func(o object) string { return sizeScale(o.Style.TextSize) }, "")
		case "image scale":
			text(func(o object) string { return sizeScale(o.Style.ImgSize) }, "")
		case "text size":
			text(func(o object) string { return sizeName(o.Style.TextSize) }, "")
		case "image size":
			text(func(o object) string { return sizeName(o.Style.ImgSize) }, "")
		case "group":
			text(func(o object) string { return o.Group }, "—")
		case "color":
			text(func(o object) string {
				if o.Style.Color == "" && len(m.st.Map.Draw) > 0 {
					return m.st.Map.Draw[0].Name
				}
				return o.Style.Color
			}, "")
			if mi.note != mixed {
				mi.noteFg = drawColor(m.st.Map, mi.note)
			}
		case "line":
			text(func(o object) string {
				if o.Style.Line == "" {
					return "solid"
				}
				return o.Style.Line
			}, "")
		case "fill":
			text(func(o object) string {
				if o.Style.Fill == 0 {
					return "off"
				}
				return fmt.Sprintf("%d%%", o.Style.Fill)
			}, "")
			mi.on = mi.note != "off"
		case "hatch":
			on, same := common(objs, func(o object) bool { return o.Style.Hatch })
			mi.on = on && same
			if !same {
				mi.note = mixed
			}
		}
		if i == m.menuSel {
			switch {
			case m.pr.editing:
				mi.name, mi.field, mi.picked, mi.note = it.name+"  "+string(m.pr.text), true, m.pr.picked, ""
				if len(m.pr.options) > 1 { // варианты пути — после каретки
					mi.note = strings.Join(m.pr.options, "  ")
				}
			case it.kind == propChoice:
				mi.note = "‹ " + mi.note + " ›"
			}
		}
		out[i] = mi
	}
	return out
}

// propsTitle — подпись меню F: что за объект или сколько их.
func (m model) propsTitle() string {
	objs := m.propTargets()
	if len(objs) == 1 {
		return objectTitle(objs[0])
	}
	return fmt.Sprintf("%d objects", len(objs))
}

// propsHints — подсказки меню F.
func (m model) propsHints() []theme.KeyHint {
	if m.pr.editing {
		return []theme.KeyHint{{Key: "enter", Do: "done"}, {Key: "ctrl+⌫", Do: "clear"}, {Key: "esc", Do: "cancel"}}
	}
	h := []theme.KeyHint{{Key: "↑↓", Do: "move"}}
	items := propsFor(m.propTargets())
	if m.menuSel < len(items) && items[m.menuSel].kind == propChoice {
		h = append(h, theme.KeyHint{Key: "←→", Do: "change"})
	} else {
		h = append(h, theme.KeyHint{Key: "enter", Do: "change"})
	}
	return append(h, theme.KeyHint{Key: "u", Do: "undo"}, theme.KeyHint{Key: "esc", Do: "close"})
}
