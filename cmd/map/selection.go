package main

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
)

// Выделение в панели objects. Курсор (pcur) — одна строка; выделение
// (msel) — несколько: Ctrl+клик добавляет или убирает строку, Alt+клик —
// всё между последней выбранной (anchor) и этой (Shift с мышью kitty
// забирает себе — для выделения текста). Пустое msel — выделен
// курсор. ↑↓ и простой клик — снова одна строка.
//
// Перетаскивание строки мышью (или всего выделения, если тащат
// выделенную): на группу — внутрь неё, на объект — в его группу, перед
// ним. Объекты и группы, одним шагом отмены.

// MaxHighlight — больше выделенных объектов на карте не подсвечивается
// (только в панели): большой выбор не тормозит карту.
const MaxHighlight = 200

// selRows — выделенные строки (ключи) в порядке дерева.
func (m model) selRows() []string {
	rows := m.objRows()
	if len(m.msel) == 0 {
		if i := m.curRow(rows); i >= 0 {
			return []string{rows[i].key()}
		}
		return nil
	}
	var out []string
	for _, r := range rows {
		if m.msel[r.key()] {
			out = append(out, r.key())
		}
	}
	// Выделенные в свёрнутых группах — тоже (их строк сейчас нет).
	for k := range m.msel {
		if !slices.Contains(out, k) {
			out = append(out, k)
		}
	}
	return out
}

// selObjIDs — выделенные объекты (строки объектов; группы — нет).
func (m model) selObjIDs() []int {
	var out []int
	for _, k := range m.selRows() {
		if id, ok := strings.CutPrefix(k, "o:"); ok {
			if n, err := strconv.Atoi(id); err == nil && m.objIndex(n) >= 0 {
				out = append(out, n)
			}
		}
	}
	return out
}

// selObjects — выделенные объекты.
func (m model) selObjects() []object {
	var out []object
	for _, id := range m.selObjIDs() {
		out = append(out, m.cv.objs[m.objIndex(id)])
	}
	return out
}

// shownSels — объекты, выделенные на карте: пока фокус — на панели
// objects (или открыто меню F, идёт правка вершин).
func (m model) shownSels() []int {
	if m.ve != nil {
		return []int{m.ve.cur.ID}
	}
	if m.sub != nil { // вычитание: A — выделена, и курсор (кандидат в B)
		out := []int{m.sub.a}
		for _, id := range m.selObjIDs() {
			if id != m.sub.a {
				out = append(out, id)
			}
		}
		return out
	}
	if m.focus == focusObjects && !m.rg.on || m.menu == menuProps {
		return m.selObjIDs()
	}
	return nil
}

// withSel — копия выделения с ключом k = on (модель копируется по
// значению — общую карту не трогаем).
func withSel(s map[string]bool, k string, on bool) map[string]bool {
	out := make(map[string]bool, len(s)+1)
	for x := range s {
		out[x] = true
	}
	if on {
		out[k] = true
	} else {
		delete(out, k)
	}
	return out
}

// panelClick — клик по строке i дерева: простой — одна строка, Ctrl —
// добавить или убрать, Alt — диапазон от anchor.
func (m model) panelClick(rows []treeRow, i int, mod tea.KeyMod) model {
	r := rows[i]
	switch {
	case mod&tea.ModCtrl != 0:
		sel := m.msel
		if len(sel) == 0 && m.pcur != "" { // было одно — оно в выделении
			sel = withSel(nil, m.pcur, true)
		}
		sel = withSel(sel, r.key(), !sel[r.key()])
		m.msel = sel
	case mod&tea.ModAlt != 0:
		a := i
		for j, x := range rows {
			if x.key() == m.anchor {
				a = j
			}
		}
		sel := map[string]bool{}
		for j := min(a, i); j <= max(a, i); j++ {
			sel[rows[j].key()] = true
		}
		m.msel = sel
		m.pcur, m.sel = r.key(), r.id
		m.cvGen++
		return m // anchor — прежний
	default:
		m.msel = nil
	}
	m.pcur, m.anchor, m.sel = r.key(), r.key(), r.id
	m.cvGen++
	return m
}

// panelDrag — что тащат в панели: строка, где нажали, и где сейчас.
type panelDrag struct {
	from, over int // номера строк дерева; over < 0 — мимо строк
	mod        tea.KeyMod
	moved      bool
}

// panelRowAt — строка дерева под клеткой (col, row) терминала; -1 — мимо
// строк (но в панели: ok), false — мимо панели.
func (m model) panelRowAt(col, row int) (int, bool) {
	l := m.layout()
	if !l.objects || m.rg.on || l.small {
		return -1, false
	}
	x0 := 1 + l.mapW + 1 // рамка, карта, линия
	y0 := 1
	if l.top {
		y0 += TopH + 1
	}
	if col < x0 || col >= x0+ObjectsW || row < y0 || row >= y0+l.mapH {
		return -1, false
	}
	vis := m.visibleTree(l.mapH)
	i := row - y0
	if i < len(vis.rows) && vis.rows[i] >= 0 {
		return vis.rows[i], true
	}
	return -1, true
}

// cellOf — клетка терминала под мышью (в пиксельном режиме — из
// пикселей).
func (m model) cellOf(x, y int) (int, int) {
	if m.mouse.pixel {
		cw, ch := m.cell()
		return x / cw, y / ch
	}
	return x, y
}

// panelMouse — мышь над панелью objects; false — не над ней.
func (m model) panelMouse(msg tea.MouseMsg) (model, tea.Cmd, bool) {
	ms := msg.Mouse()
	col, rw := m.cellOf(ms.X, ms.Y)
	i, in := m.panelRowAt(col, rw)
	if !in && m.pdrag == nil {
		return m, nil, false
	}
	rows := m.objRows()
	switch msg.(type) {
	case tea.MouseClickMsg:
		if ms.Button != tea.MouseLeft || m.cv == nil {
			return m, nil, true
		}
		m.focus = focusObjects
		if i < 0 {
			return m, nil, true
		}
		if m.sub != nil { // ждём зону B: клик по строке — она
			if r := rows[i]; r.group == "" {
				mm, cmd := m.subtractWith(r.id)
				return mm, cmd, true
			}
			return m, nil, true
		}
		m.pdrag = &panelDrag{from: i, over: i, mod: ms.Mod}
		k := rows[i].key()
		if ms.Mod == 0 && m.msel[k] { // тащить всё выделение: выбор — при отпускании
			return m, nil, true
		}
		return m.panelClick(rows, i, ms.Mod), nil, true
	case tea.MouseMotionMsg:
		if d := m.pdrag; d != nil && i != d.over {
			nd := *d
			nd.over, nd.moved = i, nd.moved || i != d.from
			m.pdrag = &nd
			m.cvGen++
		}
		return m, nil, true
	case tea.MouseReleaseMsg:
		d := m.pdrag
		m.pdrag = nil
		m.cvGen++
		if d == nil {
			return m, nil, true
		}
		if !d.moved || i < 0 || i == d.from {
			if d.mod == 0 && m.msel[rows[d.from].key()] { // клик по выделенной — одна она
				return m.panelClick(rows, d.from, 0), nil, true
			}
			return m, nil, true
		}
		var items []string
		if from := rows[d.from].key(); m.msel[from] {
			items = m.selRows()
		} else {
			items = []string{from}
		}
		mm, cmd := m.dropOn(items, rows[i])
		return mm, cmd, true
	}
	return m, nil, true
}

// dropOn — строки items (ключи) брошены на строку target: на группу —
// внутрь неё, на объект — в его группу, перед ним. Группу нельзя в себя
// и в свои подгруппы; имя уже занято там — она остаётся.
func (m model) dropOn(items []string, target treeRow) (model, tea.Cmd) {
	dest := target.group
	before := -1 // перед каким объектом (номер)
	if target.group == "" {
		o := m.cv.objs[m.objIndex(target.id)]
		dest, before = o.Group, o.ID
	}
	groups := m.cv.allGroups()
	ng := append([]string(nil), groups...)
	moveGroup := map[string]string{} // путь → новый путь
	for _, k := range items {
		g, ok := strings.CutPrefix(k, "g:")
		if !ok {
			continue
		}
		if inGroup(dest, g) || parentOf(g) == dest {
			continue // в себя, в свою подгруппу или уже там
		}
		to := baseName(g)
		if dest != "" {
			to = dest + "/" + to
		}
		if slices.Contains(ng, to) {
			m.err = fmt.Sprintf("group %s already in %s", baseName(g), dest)
			continue
		}
		moveGroup[g] = to
		for j, x := range ng {
			if inGroup(x, g) {
				ng[j] = to + strings.TrimPrefix(x, g)
			}
		}
	}
	regroup := func(p string) string {
		for from, to := range moveGroup {
			if inGroup(p, from) {
				return to + strings.TrimPrefix(p, from)
			}
		}
		return p
	}
	ids := map[int]bool{}
	for _, k := range items {
		if s, ok := strings.CutPrefix(k, "o:"); ok {
			if n, err := strconv.Atoi(s); err == nil {
				ids[n] = true
			}
		}
	}
	// Новый список объектов: брошенные — перед target (или в конце), их
	// группа — dest; у объектов в перенесённых группах — новый путь.
	c := *m.cv
	var moved, rest []object
	for _, o := range c.objs {
		if ids[o.ID] && o.ID != before {
			moved = append(moved, o)
		} else {
			rest = append(rest, o)
		}
	}
	var objs []object
	placed := false
	for _, o := range rest {
		if o.ID == before && !placed {
			objs = append(objs, moved...)
			placed = true
		}
		objs = append(objs, o)
	}
	if !placed {
		objs = append(objs, moved...)
	}
	for i, o := range objs {
		g := regroup(o.Group)
		if ids[o.ID] {
			g = dest
		}
		if g != o.Group {
			o.Group = g
			c.nextRev++
			o.Rev = c.nextRev
			objs[i] = o
		}
	}
	// Изменения — только то, что сдвинулось: брошенные — прочь (с конца) и
	// на новые места (по порядку), у прочих сменилась только группа — на
	// месте. Шаг истории — по объектам правки, а не по всему холсту.
	var ch []objChange
	for i := len(c.objs) - 1; i >= 0; i-- {
		if o := c.objs[i]; ids[o.ID] && o.ID != before {
			ch = append(ch, objChange{before: &o, at: i})
		}
	}
	for i := range objs {
		if o := objs[i]; ids[o.ID] && o.ID != before {
			ch = append(ch, objChange{after: &o, at: i})
		}
	}
	for i := range objs {
		o := objs[i]
		if ids[o.ID] && o.ID != before {
			continue
		}
		if j := indexOf(c.objs, o.ID); j >= 0 && c.objs[j].Group != o.Group {
			old := c.objs[j]
			ch = append(ch, objChange{before: &old, after: &o, at: i})
		}
	}
	m.cv = &c
	if dest != "" {
		m.folded = withFold(m.folded, dest, false)
	}
	return m.commitGroups(ng, ch, m.sel)
}

// visibleTreeRows — что видно в панели высотой h: номер строки дерева на
// каждой строке панели (-1 — строка поля новой группы или пусто).
type visibleTreeRows struct {
	rows  []int
	field bool // первая строка — поле новой группы
}

// visibleTree — строки панели высотой h: курсор — в окне.
func (m model) visibleTree(h int) visibleTreeRows {
	tree := m.objRows()
	var v visibleTreeRows
	n := 0
	if m.pg.editing && m.pg.rename == "" {
		v.rows = append(v.rows, -1)
		v.field = true
		n = 1
	}
	cur := m.curRow(tree)
	top := min(max(cur-(h-n)+1, 0), max(len(tree)-(h-n), 0))
	for i := top; i < len(tree) && len(v.rows) < h; i++ {
		v.rows = append(v.rows, i)
	}
	return v
}
