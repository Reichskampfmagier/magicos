package main

import (
	"fmt"
	"image/color"
	"sort"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"magicos/internal/theme"
)

// Панель objects — дерево: группы (папки), в них подгруппы, потом
// объекты. Группа — путь «a/b»; объект знает путь своей группы.
//   - ↑↓ — курсор; ← — свернуть группу (на объекте и свёрнутой — к
//     родителю), → — развернуть; Enter — к объекту или свернуть/развернуть;
//   - A — новая группа внутри той, где курсор (имя — прямо в строке);
//   - F — у объекта свойства (в них — group), у группы — переименовать;
//   - X — удалить объект или группу со всем содержимым (сразу: отменяется U);
//   - S — сортировка (custom · name · kind), запоминается;
//   - Alt+↑↓ — свой порядок (custom): строка среди соседей того же уровня.

// Сортировки панели.
var sortNames = []string{"custom", "name", "kind"}

// treeRow — строка дерева: группа (path) или объект (id), глубина.
type treeRow struct {
	group string // путь группы; "" — строка объекта
	id    int
	depth int
}

// rowKey — курсор панели: «g:путь» или «o:номер».
func (r treeRow) key() string {
	if r.group != "" {
		return "g:" + r.group
	}
	return fmt.Sprintf("o:%d", r.id)
}

// parentOf — родитель группы: «a/b» → «a», «a» → "".
func parentOf(path string) string {
	if i := strings.LastIndex(path, "/"); i >= 0 {
		return path[:i]
	}
	return ""
}

// baseName — имя группы без родителей.
func baseName(path string) string { return path[strings.LastIndex(path, "/")+1:] }

// inGroup — путь p — это g или внутри g.
func inGroup(p, g string) bool { return p == g || strings.HasPrefix(p, g+"/") }

// allGroups — группы холста, вместе с теми, что известны только по
// объектам (из чужого файла), по порядку.
func (c *canvas) allGroups() []string {
	out := append([]string(nil), c.groups...)
	have := map[string]bool{}
	for _, g := range out {
		have[g] = true
	}
	add := func(g string) {
		for g != "" && !have[g] {
			have[g] = true
			out = append(out, g)
			g = parentOf(g)
		}
	}
	for _, g := range c.groups {
		add(parentOf(g))
	}
	for _, o := range c.objs {
		add(o.Group)
	}
	return out
}

// objRows — строки дерева при сортировке how; свёрнутые группы — без
// содержимого.
func (m model) objRows() []treeRow {
	if m.cv == nil {
		return nil
	}
	groups := m.cv.allGroups()
	how := m.objSort()
	less := func(a, b string) bool { return strings.ToLower(a) < strings.ToLower(b) }
	var out []treeRow
	var walk func(parent string, depth int)
	walk = func(parent string, depth int) {
		var kids []string
		for _, g := range groups {
			if parentOf(g) == parent {
				kids = append(kids, g)
			}
		}
		if how != "custom" {
			sort.SliceStable(kids, func(i, j int) bool { return less(baseName(kids[i]), baseName(kids[j])) })
		}
		for _, g := range kids {
			out = append(out, treeRow{group: g, depth: depth})
			if !m.folded[g] {
				walk(g, depth+1)
			}
		}
		var objs []object
		for _, o := range m.cv.objs {
			if o.Group == parent {
				objs = append(objs, o)
			}
		}
		switch how {
		case "name":
			sort.SliceStable(objs, func(i, j int) bool { return less(objectTitle(objs[i]), objectTitle(objs[j])) })
		case "kind":
			order := map[string]int{kindPoint: 0, kindText: 1, kindLine: 2, kindZone: 3}
			sort.SliceStable(objs, func(i, j int) bool { return order[objs[i].Kind] < order[objs[j].Kind] })
		}
		for _, o := range objs {
			out = append(out, treeRow{id: o.ID, depth: depth})
		}
	}
	walk("", 0)
	return out
}

// objSort — сортировка панели.
func (m model) objSort() string {
	for _, s := range sortNames {
		if s == m.set.ObjSort {
			return s
		}
	}
	return "custom"
}

// curRow — строка под курсором и её номер; курсора нет или строки нет —
// первая (или -1, если строк нет).
func (m model) curRow(rows []treeRow) int {
	for i, r := range rows {
		if r.key() == m.pcur {
			return i
		}
	}
	if m.sel > 0 { // курсор не ставили — на выбранном объекте
		for i, r := range rows {
			if r.group == "" && r.id == m.sel {
				return i
			}
		}
	}
	if len(rows) == 0 {
		return -1
	}
	return 0
}

// setCursor — курсор на строку r; на объекте — он выбран, на группе —
// выбора нет.
func (m model) setCursor(r treeRow) model {
	m.pcur, m.anchor, m.msel = r.key(), r.key(), nil
	m.sel = r.id
	m.cvGen++
	return m
}

// groupUI — поле имени группы в панели.
type groupUI struct {
	editing bool
	text    []rune
	picked  time.Time
	rename  string // какую группу переименовываем; "" — новая
	parent  string // где новая
}

// objectsKey — клавиша в панели objects; false — не её.
func (m model) objectsKey(msg tea.KeyPressMsg, k string) (model, tea.Cmd, bool) {
	if m.pg.editing {
		return m.groupFieldKey(msg, k)
	}
	if m.cv == nil {
		return m, nil, false
	}
	rows := m.objRows()
	i := m.curRow(rows)
	if k == "a" { // новая группа — и в пустом холсте
		parent := ""
		if i >= 0 {
			if r := rows[i]; r.group != "" {
				parent = r.group
			} else if o, _, ok := m.selected(); ok {
				parent = o.Group
			}
		}
		m.pg = groupUI{editing: true, picked: time.Now(), parent: parent}
		return m, m.keepPulsing(), true
	}
	if i < 0 {
		return m, nil, false
	}
	r := rows[i]
	switch k {
	case "esc":
		if len(m.msel) > 0 { // снять выделение — останется курсор
			m.msel = nil
			m.cvGen++
			return m, nil, true
		}
		return m, nil, false
	case "up":
		return m.setCursor(rows[(i+len(rows)-1)%len(rows)]), nil, true
	case "down":
		return m.setCursor(rows[(i+1)%len(rows)]), nil, true
	case "right":
		if r.group != "" && m.folded[r.group] {
			m.folded = withFold(m.folded, r.group, false)
			m.cvGen++
		}
		return m, nil, true
	case "left":
		switch {
		case r.group != "" && !m.folded[r.group]:
			m.folded = withFold(m.folded, r.group, true)
			m.cvGen++
		case r.group != "" && parentOf(r.group) != "":
			m = m.setCursor(treeRow{group: parentOf(r.group)})
		case r.group == "":
			if o, _, ok := m.selected(); ok && o.Group != "" {
				m = m.setCursor(treeRow{group: o.Group})
			}
		}
		return m, nil, true
	case "enter":
		if r.group != "" {
			m.folded = withFold(m.folded, r.group, !m.folded[r.group])
			m.cvGen++
			return m, nil, true
		}
		o := m.cv.objs[m.objIndex(r.id)]
		c := objectCenter(o)
		return m.jump(view{Lat: c[1], Lon: c[0], Zoom: m.view.Zoom}), nil, true
	case "f":
		if len(m.selObjIDs()) == 0 && r.group != "" { // группа — её меню
			return m.openMenu(menuGroup), nil, true
		}
		return m.openProps(), nil, true
	case "x":
		mm, cmd := m.deleteRows(m.selRows())
		return mm, cmd, true
	case "s":
		return m.openMenu(menuSort), nil, true
	case "alt+up", "alt+down":
		d := -1
		if k == "alt+down" {
			d = 1
		}
		mm, cmd := m.moveRow(r, d)
		return mm, cmd, true
	}
	return m, nil, false
}

// withFold — копия карты свёрнутых групп с g = v (модель копируется по
// значению — общую карту не трогаем).
func withFold(f map[string]bool, g string, v bool) map[string]bool {
	out := make(map[string]bool, len(f)+1)
	for k, x := range f {
		out[k] = x
	}
	out[g] = v
	return out
}

// groupFieldKey — поле имени группы: Enter — новая или новое имя, Esc —
// бросить. Имя — без «/».
func (m model) groupFieldKey(msg tea.KeyPressMsg, k string) (model, tea.Cmd, bool) {
	switch k {
	case "enter":
		u := m.pg
		m.pg = groupUI{}
		name := strings.TrimSpace(strings.ReplaceAll(string(u.text), "/", "-"))
		if u.rename != "" {
			mm, cmd := m.renameGroup(u.rename, name)
			return mm, cmd, true
		}
		if name == "" {
			return m, nil, true
		}
		mm, cmd := m.addGroup(u.parent, name)
		return mm, cmd, true
	case "esc":
		m.pg = groupUI{}
		return m, nil, true
	}
	if t, ok := theme.EditText(msg, m.pg.text, NameMax); ok {
		m.pg.text = t
	}
	return m, nil, true
}

// addGroup — новая группа name в parent (такая есть — курсор на неё).
func (m model) addGroup(parent, name string) (model, tea.Cmd) {
	path := name
	if parent != "" {
		path = parent + "/" + name
	}
	groups := m.cv.allGroups()
	for _, g := range groups {
		if g == path {
			return m.setCursor(treeRow{group: path}), nil
		}
	}
	m, cmd := m.commitGroups(append(groups, path), nil, 0)
	if parent != "" {
		m.folded = withFold(m.folded, parent, false)
	}
	return m.setCursor(treeRow{group: path}), cmd
}

// renameGroup — группа from получает имя name (подгруппы и объекты — за
// ней); пустое имя или такое уже есть — ничего.
func (m model) renameGroup(from, name string) (model, tea.Cmd) {
	if name == "" || name == baseName(from) {
		return m, nil
	}
	to := name
	if p := parentOf(from); p != "" {
		to = p + "/" + name
	}
	groups := m.cv.allGroups()
	for _, g := range groups {
		if g == to {
			m.err = "group " + name + " already exists"
			return m, nil
		}
	}
	move := func(p string) string { return to + strings.TrimPrefix(p, from) }
	var ng []string
	for _, g := range groups {
		if inGroup(g, from) {
			g = move(g)
		}
		ng = append(ng, g)
	}
	ch, c := m.regroup(func(o object) (string, bool) {
		if inGroup(o.Group, from) {
			return move(o.Group), true
		}
		return "", false
	})
	m.cv = c
	m, cmd := m.commitGroups(ng, ch, 0)
	return m.setCursor(treeRow{group: to}), cmd
}

// regroup — изменения объектов, у которых f даёт новую группу; холст — с
// новой ревизией.
func (m model) regroup(f func(object) (string, bool)) ([]objChange, *canvas) {
	c := *m.cv
	var ch []objChange
	for i, o := range c.objs {
		g, ok := f(o)
		if !ok {
			continue
		}
		before, after := o, o
		after.Group = g
		c.nextRev++
		after.Rev = c.nextRev
		ch = append(ch, objChange{before: &before, after: &after, at: i})
	}
	return ch, &c
}

// deleteRows — выделенные строки (объекты и группы со всем содержимым) —
// прочь одним шагом (отменяется U). Курсор — на строку рядом.
func (m model) deleteRows(keys []string) (model, tea.Cmd) {
	if len(keys) == 0 {
		return m, nil
	}
	gone := map[string]bool{}
	ids := map[int]bool{}
	for _, k := range keys {
		if g, ok := strings.CutPrefix(k, "g:"); ok {
			gone[g] = true
		} else if id, err := strconv.Atoi(strings.TrimPrefix(k, "o:")); err == nil {
			ids[id] = true
		}
	}
	in := func(p string) bool {
		for g := range gone {
			if inGroup(p, g) {
				return true
			}
		}
		return false
	}
	// Куда курсор: следующая строка, которая остаётся.
	rows := m.objRows()
	next := ""
	for i := m.curRow(rows) + 1; i < len(rows); i++ {
		r := rows[i]
		if r.group != "" && !in(r.group) || r.group == "" && !ids[r.id] && !in(m.cv.objs[m.objIndex(r.id)].Group) {
			next = r.key()
			break
		}
	}
	var ng []string
	for _, g := range m.cv.allGroups() {
		if !in(g) {
			ng = append(ng, g)
		}
	}
	var ch []objChange
	n := 0 // сколько уже убрано: места — в списке до правки
	for i, o := range m.cv.objs {
		if ids[o.ID] || in(o.Group) {
			o := o
			ch = append(ch, objChange{before: &o, at: i - n})
			n++
		}
	}
	sel := 0 // выбор после правки — и для «вернуть» (Shift+U)
	if id, err := strconv.Atoi(strings.TrimPrefix(next, "o:")); err == nil {
		sel = id
	}
	if len(gone) == 0 { // только объекты — группы не трогаем
		m, cmd := m.commit(ch, sel)
		m.msel, m.pcur = nil, next
		return m, cmd
	}
	m, cmd := m.commitGroups(ng, ch, sel)
	m.msel, m.pcur = nil, next
	return m, cmd
}

// Меню группы (F на группе): name — имя прямо в строке; in — в какую
// группу положить (←→; себя и свои подгруппы — нельзя). Отменяется U.

// curGroup — группа под курсором; "" — не группа.
func (m model) curGroup() string {
	if g, ok := strings.CutPrefix(m.pcur, "g:"); ok {
		return g
	}
	return ""
}

// groupMenuItems — пункты меню группы.
func (m model) groupMenuItems() []menuItem {
	g := m.curGroup()
	in := parentOf(g)
	if in == "" {
		in = "—"
	}
	items := []menuItem{{key: "n", name: "name", on: true, note: baseName(g)}, {key: "i", name: "in", on: in != "—", note: in}}
	if m.pg.editing {
		items[0].name, items[0].field, items[0].picked, items[0].note = "name  "+string(m.pg.text), true, m.pg.picked, ""
	} else if m.menuSel == 1 {
		items[1].note = "‹ " + in + " ›"
	}
	return items
}

// groupMenuKey — клавиша в меню группы; false — пусть обработает общее.
func (m model) groupMenuKey(msg tea.KeyPressMsg, k string) (model, tea.Cmd, bool) {
	g := m.curGroup()
	if g == "" {
		m.menu = menuNone
		return m, nil, false
	}
	if m.pg.editing {
		if k == "enter" || k == "esc" {
			mm, cmd, _ := m.groupFieldKey(msg, k)
			mm.menu = menuGroup
			return mm, cmd, true
		}
		return m.groupFieldKey(msg, k)
	}
	switch k {
	case "n", "shift+n":
		m.menuSel = 0
		fallthrough
	case "enter":
		if m.menuSel == 0 {
			m.pg = groupUI{editing: true, picked: time.Now(), rename: g, text: []rune(baseName(g))}
			return m, m.keepPulsing(), true
		}
		return m, nil, true
	case "i", "shift+i":
		m.menuSel = 1
		return m, nil, true
	case "left", "right":
		if m.menuSel != 1 {
			return m, nil, true
		}
		d := 1
		if k == "left" {
			d = -1
		}
		// Куда можно: никуда или в группу не из своих.
		targets := []string{""}
		for _, x := range m.cv.allGroups() {
			if !inGroup(x, g) {
				targets = append(targets, x)
			}
		}
		to := stepIn(targets, parentOf(g), d)
		if to == parentOf(g) {
			return m, nil, true
		}
		mm, cmd := m.moveGroupInto(g, to)
		return mm, cmd, true
	case "u":
		mm, cmd := m.undo(true)
		return mm, cmd, true
	case "shift+u":
		mm, cmd := m.undo(false)
		return mm, cmd, true
	}
	return m, nil, false
}

// moveGroupInto — группа g — внутрь dest ("" — наверх).
func (m model) moveGroupInto(g, dest string) (model, tea.Cmd) {
	if dest == "" { // наверх: как бросить на группу верхнего уровня нельзя — переносим сами
		to := baseName(g)
		for _, x := range m.cv.allGroups() {
			if x == to {
				m.err = "group " + to + " already at the top"
				return m, nil
			}
		}
		ng := []string{}
		for _, x := range m.cv.allGroups() {
			if inGroup(x, g) {
				x = to + strings.TrimPrefix(x, g)
			}
			ng = append(ng, x)
		}
		ch, c := m.regroup(func(o object) (string, bool) {
			if inGroup(o.Group, g) {
				return to + strings.TrimPrefix(o.Group, g), true
			}
			return "", false
		})
		m.cv = c
		m, cmd := m.commitGroups(ng, ch, 0)
		m.pcur = "g:" + to
		return m, cmd
	}
	m, cmd := m.dropOn([]string{"g:" + g}, treeRow{group: dest})
	m.pcur = "g:" + dest + "/" + baseName(g)
	return m, cmd
}

// moveRow — Alt+↑↓ (сортировка custom): строка r на d среди соседей того
// же уровня — объект в списке объектов, группа — в списке групп.
func (m model) moveRow(r treeRow, d int) (model, tea.Cmd) {
	if m.objSort() != "custom" {
		m.err = "own order — sort: custom"
		return m, nil
	}
	if r.group != "" {
		groups := m.cv.allGroups()
		var sib []int // номера соседей в groups
		cur := -1
		for i, g := range groups {
			if parentOf(g) == parentOf(r.group) {
				if g == r.group {
					cur = len(sib)
				}
				sib = append(sib, i)
			}
		}
		j := cur + d
		if cur < 0 || j < 0 || j >= len(sib) {
			return m, nil
		}
		ng := append([]string(nil), groups...)
		ng[sib[cur]], ng[sib[j]] = ng[sib[j]], ng[sib[cur]]
		return m.commitGroups(ng, nil, 0)
	}
	i := m.objIndex(r.id)
	o := m.cv.objs[i]
	// Соседний объект той же группы по списку.
	j := i + d
	for j >= 0 && j < len(m.cv.objs) && m.cv.objs[j].Group != o.Group {
		j += d
	}
	if j < 0 || j >= len(m.cv.objs) {
		return m, nil
	}
	before := o
	return m.commit([]objChange{{before: &before, at: i}, {after: &o, at: j}}, o.ID)
}

// objectsTree — панель objects высотой h: дерево; курсор — в окне;
// выделенные — ярче; куда бросят тащимое — со стрелкой.
func (m model) objectsTree(st theme.Styles, h int) []string {
	rows := make([]string, h)
	tree := m.objRows()
	field := func(prefix string) string {
		return prefix + st.Selected.Render(string(m.pg.text)) +
			lipgloss.NewStyle().Foreground(st.Blink(m.now, m.pg.picked)).Render(theme.GlyphCaret)
	}
	if len(tree) == 0 && !m.pg.editing {
		rows[0] = st.Dim.Render(" no objects")
		return rows
	}
	cur := m.curRow(tree)
	focused := m.focus == focusObjects && !m.rg.on
	selected := map[string]bool{}
	if focused {
		for _, k := range m.selRows() {
			selected[k] = true
		}
	}
	dropAt := -1
	if d := m.pdrag; d != nil && d.moved {
		dropAt = d.over
	}
	vis := m.visibleTree(h)
	for n, i := range vis.rows {
		if i < 0 { // поле новой группы
			depth := 0
			if m.pg.parent != "" {
				depth = strings.Count(m.pg.parent, "/") + 1
			}
			rows[n] = field(" " + strings.Repeat("  ", depth) + theme.GlyphFolded + " ")
			continue
		}
		r := tree[i]
		// Как в regions и меню: у курсора, выделенных и цели перетаскивания —
		// фон до края панели (доля серого), буквы ярче.
		lead, lit := " ", false
		switch {
		case i == dropAt:
			lead, lit = "»", true
		case i == cur && focused:
			lead, lit = theme.GlyphCursor, true
		case selected[r.key()]:
			lit = true
		}
		var bg lipgloss.Style
		nameC := st.Gray[2]
		if lit {
			bg, nameC = lipgloss.NewStyle().Background(st.Tint[theme.Inactive]), st.Gray[3]
		}
		fg := func(c color.Color) lipgloss.Style { return bg.Foreground(c) }
		pad := strings.Repeat("  ", r.depth)
		var s string
		if r.group != "" {
			fold := theme.GlyphUnfolded
			if m.folded[r.group] {
				fold = theme.GlyphFolded
			}
			count := 0
			for _, o := range m.cv.objs {
				if inGroup(o.Group, r.group) {
					count++
				}
			}
			if m.pg.editing && m.pg.rename == r.group {
				s = field(fg(st.Gray[3]).Render(lead+pad) + fg(st.Gray[1]).Render(fold+" "))
			} else {
				s = fg(st.Gray[3]).Render(lead+pad) + fg(st.Gray[1]).Render(fold+" ") +
					fg(nameC).Render(ansi.Truncate(baseName(r.group), ObjectsW-8-len(pad), "…")) +
					fg(st.Gray[0]).Render(fmt.Sprintf(" %d", count))
			}
		} else {
			o := m.cv.objs[m.objIndex(r.id)]
			glyph := map[string]string{kindPoint: "•", kindLine: "╱", kindZone: "▱", kindText: "T"}[o.Kind]
			s = fg(st.Gray[3]).Render(lead+pad) + fg(drawColor(st.Map, o.Style.Color)).Render(glyph) +
				fg(nameC).Render(" "+ansi.Truncate(objectTitle(o), ObjectsW-4-len(pad), "…"))
		}
		if gap := ObjectsW - lipgloss.Width(s); gap > 0 {
			s += bg.Render(strings.Repeat(" ", gap)) // фон — до края панели
		}
		rows[n] = s
	}
	return rows
}

// objectsHints — подсказки панели objects.
func (m model) objectsHints() []theme.KeyHint {
	if m.pg.editing {
		return []theme.KeyHint{{Key: "enter", Do: "done"}, {Key: "ctrl+⌫", Do: "clear"}, {Key: "esc", Do: "cancel"}}
	}
	h := []theme.KeyHint{{Key: "↑↓", Do: "move"}, {Key: "←→", Do: "fold"}, {Key: "enter", Do: "go"},
		{Key: "a", Do: "new group"}, {Key: "f", Do: "edit"}, {Key: "x", Do: "delete"}, {Key: "s", Do: "sort"},
		{Key: "ctrl/alt+click", Do: "select"}, {Key: "drag", Do: "move into group"}}
	if len(m.msel) > 0 {
		h = append(h, theme.KeyHint{Key: "esc", Do: "unselect"})
	}
	if m.objSort() == "custom" {
		h = append(h, theme.KeyHint{Key: "alt+↑↓", Do: "order"})
	}
	return h
}

// sortItems — пункты меню S: сортировки, текущая — ●.
func (m model) sortItems() []menuItem {
	out := make([]menuItem, len(sortNames))
	for i, s := range sortNames {
		out[i] = menuItem{key: s[:1], name: s, on: s == m.objSort()}
	}
	return out
}

// setSort — сортировка панели; запоминается.
func (m model) setSort(i int) (model, tea.Cmd) {
	m.set.ObjSort = sortNames[i]
	m.cvGen++
	return m, m.saveSet()
}
