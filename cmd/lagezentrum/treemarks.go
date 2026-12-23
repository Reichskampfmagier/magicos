package main

import (
	"fmt"
	"image/color"
	"maps"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"magicos/internal/theme"
)

// Метки в строках дерева. Слева — поле в две клетки, в нём одно из трёх, по
// старшинству: «>>» — сюда отпустят перетаскиваемое, «>» — курсор, ⧐ —
// файл открыт в одной из вкладок (оранжевый; открылся — сначала тусклый).
// Перед именем — ещё две: треугольник у папки или значок типа файла
// (icons.go), тусклее имени; у слоя перед значком — ↑ (к файлу над ним).
//
// Каждая метка — картинка kitty на две клетки (theme.FoldMark, Chevron,
// UpArrow, OpenMark, IconMark): знаки из шрифта мелкие и разной величины. Картинки
// передаются терминалу один раз на размер клетки и цвет; пока их нет или
// терминал не kitty — знаком.

// TreeGutter — поле слева от строк дерева: клетка выделения («▌»,
// select.go) и две клетки метки.
const (
	SelectW    = 1
	TreeGutter = SelectW + 2
)

// mark — метка строки.
type mark int

const (
	markFolded mark = iota
	markUnfolded
	markCursor
	markMove
	markLayer
	markOpen
	markNote // типы файлов (icons.go)
	markBericht
	markSuper
	markBoard
	nMarks
)

// glyph — метка знаком.
func (k mark) glyph() string {
	return [nMarks]string{theme.GlyphFolded, theme.GlyphUnfolded, theme.GlyphRight,
		theme.GlyphMove, theme.GlyphUp, theme.GlyphOpenFile,
		theme.GlyphNote, theme.GlyphBericht, theme.GlyphSuperfile, theme.GlyphBoard}[k]
}

// draw — метка картинкой на две клетки w×h.
func (k mark) draw(w, h int, c color.Color) []byte {
	switch k {
	case markCursor:
		return theme.Chevron(w, h, c, false)
	case markMove:
		return theme.Chevron(w, h, c, true)
	case markLayer:
		return theme.UpArrow(w, h, c)
	case markOpen:
		return theme.OpenMark(w, h, c)
	case markNote, markBericht, markSuper, markBoard:
		return theme.IconMark(w, h, c, icons[k])
	}
	return theme.FoldMark(w, h, c, k == markUnfolded)
}

// MarkPicID — первый номер картинок меток у терминала.
const MarkPicID = 0x1A6200

// markKey — ключ картинки метки: размер клетки, цвет, какая.
func (m model) markKey(k mark, fg color.Color) string { return fmt.Sprint("mark", m.cw, m.ch, fg, k) }

// syncMarkPics — передать терминалу картинки меток (как стрелки
// сортировки, sort.go): каждую — в цветах строк, где она бывает.
func (m model) syncMarkPics() tea.Cmd {
	if !m.open || !m.bgKnown || m.cw <= 0 || m.ch <= 0 || m.markPics == nil {
		return nil
	}
	cw, ch := m.cw, m.ch
	var specs []theme.PicSpec
	for k := range markNote {
		for _, s := range []lipgloss.Style{m.st.List.File, m.cursorStyle(m.st), m.st.Row, m.st.Header, m.st.Dim} {
			fg := s.GetForeground()
			specs = append(specs, theme.PicSpec{Key: m.markKey(k, fg), Cols: 2, Rows: 1,
				Draw: func() []byte { return k.draw(cw, ch, fg) }})
		}
	}
	for _, fg := range []color.Color{m.st.Palette.OpenFile, m.st.Faint(m.st.Palette.OpenFile)} { // горит и погас
		specs = append(specs, theme.PicSpec{Key: m.markKey(markOpen, fg), Cols: 2, Rows: 1,
			Draw: func() []byte { return markOpen.draw(cw, ch, fg) }})
	}
	for _, t := range fileTypes { // у значка типа цвет один
		fg := m.iconStyle(t, m.st.Row).GetForeground()
		specs = append(specs, theme.PicSpec{Key: m.markKey(t.mark, fg), Cols: 2, Rows: 1,
			Draw: func() []byte { return t.mark.draw(cw, ch, fg) }})
	}
	return m.markPics.Sync(specs)
}

// markCells — метка k в стиле строки s, две клетки: картинкой, если она уже
// у терминала (фон строки — под ней), иначе знаком.
func (m model) markCells(k mark, s lipgloss.Style) string {
	key := m.markKey(k, s.GetForeground())
	if m.cw <= 0 || m.markPics == nil || !m.markPics.Sent(key) {
		g := k.glyph()
		return s.Render(g + strings.Repeat(" ", max(2-ansi.StringWidth(g), 0)))
	}
	ph := theme.PlaceholderRow(m.markPics.ID(key), 0, 2)
	if bg := s.GetBackground(); bg != nil {
		if _, none := bg.(lipgloss.NoColor); !none {
			return ansi.Style{}.BackgroundColor(bg).Styled(ph)
		}
	}
	return ph
}

// treeMarks — метки строки r в стиле s: поле слева, отступ и место перед
// именем.
func (m model) treeMarks(r treeRow, s lipgloss.Style, cursor bool) string {
	sel := s.Render(strings.Repeat(" ", SelectW))
	if m.tree.marked[r.path] {
		sel = s.Foreground(m.st.List.SelectMark.GetForeground()).Render(theme.GlyphSelect)
	}
	gutter, before := s.Render(strings.Repeat(" ", TreeGutter-SelectW)), s.Render("  ")
	switch d := m.dropTo(); {
	case d.kind == dropInto && d.path == r.path:
		gutter = m.markCells(markMove, s)
	case cursor:
		gutter = m.markCells(markCursor, s)
	case m.isOpen(r):
		gutter = m.markCells(markOpen, m.openStyle(s, r.path))
	}
	switch {
	case r.e.dir:
		k := markFolded
		if m.tree.open[r.path] {
			k = markUnfolded
		}
		before = m.markCells(k, m.foldStyle(s))
	default:
		if t, ok := typeOf(r.e.name); ok {
			before = m.markCells(t.mark, m.iconStyle(t, s))
		}
		if r.layer {
			before = m.markCells(markLayer, s) + before
		}
	}
	return sel + gutter + s.Render(strings.Repeat("  ", r.depth)) + before
}

// iconStyle — значок типа t в строке стиля s: тусклый цвет типа, фон
// строки.
func (m model) iconStyle(t fileType, s lipgloss.Style) lipgloss.Style {
	switch t.kind {
	case kindText:
		return s.Foreground(m.st.Palette.IconBericht)
	case kindSuper:
		return s.Foreground(m.st.Palette.IconSuper)
	case kindBoard:
		return s.Foreground(m.st.Palette.IconBoard)
	}
	return s.Foreground(m.st.Palette.IconNote)
}

// foldStyle — треугольник папки в строке стиля s: тусклее имени, фон
// строки.
func (m model) foldStyle(s lipgloss.Style) lipgloss.Style {
	return s.Foreground(m.st.Header.GetForeground())
}

// isOpen — файл строки r открыт в какой-нибудь вкладке.
func (m model) isOpen(r treeRow) bool { return !r.e.dir && slices.Contains(m.tabs, r.path) }

// openStyle — знак открытого файла p в строке стиля s: оранжевый; только
// что открытого — сначала тёмный того же цвета, потом горит.
func (m model) openStyle(s lipgloss.Style, p string) lipgloss.Style {
	c := m.st.Palette.OpenFile
	if since, ok := m.lit[p]; ok && !theme.Appeared(m.now, since) {
		c = m.st.Faint(c)
	}
	return s.Foreground(c)
}

// flickMsg — кадр загорания.
type flickMsg time.Time

func flickTick() tea.Cmd {
	return tea.Tick(theme.PulseFrame, func(t time.Time) tea.Msg { return flickMsg(t) })
}

// lightUp — файлы, которых не было во вкладках (was), загораются;
// переехавшие (moves) — не открыты, а переименованы.
func (m model) lightUp(was []string, moves [][2]string) (model, tea.Cmd) {
	var opened []string
	for _, p := range m.tabs {
		moved := slices.ContainsFunc(moves, func(mv [2]string) bool { return p == mv[1] || strings.HasPrefix(p, mv[1]+"/") })
		if p != "" && !moved && !slices.Contains(was, p) {
			opened = append(opened, p)
		}
	}
	if len(opened) == 0 {
		return m, nil
	}
	ticking := len(m.lit) > 0
	m.now = time.Now()
	lit := map[string]time.Time{}
	maps.Copy(lit, m.lit)
	for _, p := range opened {
		lit[p] = m.now
	}
	m.lit = lit
	if ticking {
		return m, nil
	}
	return m, flickTick()
}

// flick — следующий кадр; все горят — кадры кончаются.
func (m model) flick(t time.Time) (model, tea.Cmd) {
	m.now = t
	lit := map[string]time.Time{}
	for p, since := range m.lit {
		if !theme.Appeared(t, since) {
			lit[p] = since
		}
	}
	m.lit = lit
	if len(lit) == 0 {
		return m, nil
	}
	return m, flickTick()
}

// Перемещение мышью. Над папкой (или с Alt над файлом — вложить слоем) «>>»
// стоит у неё самой; над файлом и ниже строк — между строками: «>>»
// в поле слева и белая линия до края дерева, с отступом папки, куда
// ляжет файл. Линия — картинка поверх кадра, серединой на границе строк; без
// картинок — подчёркнутая строка над границей.

type dropKind int

const (
	dropNone dropKind = iota
	dropInto          // в папку или слоем в файл path
	dropGap           // между строками gap-1 и gap
)

// dropPlace — куда сейчас отпустят перетаскиваемое.
type dropPlace struct {
	kind  dropKind
	path  string
	gap   int
	depth int // отступ линии
}

// dropTo — место под мышью. Ниже нажатой строки линия идёт под файлом
// (вместе с его слоями), выше — над ним.
func (m model) dropTo() dropPlace {
	t := &m.tree
	switch {
	case !t.drag || t.drop < -1 || t.drop >= len(t.rows):
		return dropPlace{}
	case t.drop < 0:
		if t.alt {
			return dropPlace{}
		}
		return dropPlace{kind: dropGap, gap: len(t.rows)}
	}
	i := t.drop
	r := t.rows[i]
	if t.isDragged(r.path) {
		return dropPlace{} // на своём месте
	}
	if t.alt {
		if parent, ok := m.nestAt(t.dragged(), i); ok {
			return dropPlace{kind: dropInto, path: parent}
		}
		return dropPlace{}
	}
	if r.e.dir {
		return dropPlace{kind: dropInto, path: r.path}
	}
	below := true // тащат вниз
	for _, a := range t.rows[i:] {
		if a.path == t.press {
			below = false
		}
	}
	for i > 0 && t.rows[i].layer { // слои — вместе со своим файлом
		i--
	}
	d := dropPlace{kind: dropGap, gap: i, depth: t.rows[i].depth}
	if below {
		for d.gap++; d.gap < len(t.rows) && t.rows[d.gap].layer; d.gap++ {
		}
	}
	return d
}

// DropPicID — номер картинки линии перемещения у терминала.
const DropPicID = 0x1A6300

// dropSpot — где на экране линия: граница под строкой row терминала, от
// столбца col, cells клеток; сама линия — с клетки from. Нулевое — нет.
type dropSpot struct{ row, col, cells, from, cw, ch int }

// dropLine — линия у терминала. Она печатается в обход кадра, командами в
// фоне, а они могут прийти не по порядку, поэтому в пути — не больше одной
// (busy); мышь за это время ушла — следом уходит новая. Общая у копий
// модели (как theme.Pics).
type dropLine struct {
	shown, sent dropSpot
	busy        bool
}

type dropPayload struct {
	owner *dropLine
	data  string
}

func (p dropPayload) String() string { return p.data }

// graphics — картинки в строках уже показываются: линия — тоже картинкой.
func (m model) graphics() bool {
	return m.cw > 0 && m.ch > 0 && m.markPics != nil && m.markPics.Sent(m.markKey(markMove, m.st.List.File.GetForeground()))
}

// dropSpot — где сейчас быть линии.
func (m model) dropSpot() dropSpot {
	d, l := m.dropTo(), m.layout()
	if d.kind != dropGap || !m.graphics() || !l.tree || m.menu || m.help {
		return dropSpot{}
	}
	// Первая строка дерева — в строке 1 терминала: граница над строкой gap
	// — под строкой терминала gap-top.
	row := max(min(d.gap-m.tree.top, l.h), 0)
	return dropSpot{row: row, col: 1 + SelectW, cells: l.treeW - SelectW, from: min(TreeGutter-SelectW+2*d.depth, l.treeW-SelectW-1), cw: m.cw, ch: m.ch}
}

// syncDrop — показать линию там, где ей быть, или убрать.
func (m model) syncDrop() tea.Cmd {
	p := m.dropPic
	if p == nil || p.busy {
		return nil
	}
	want := m.dropSpot()
	if want == p.shown {
		return nil
	}
	p.busy, p.sent = true, want
	c := m.st.Selected.GetForeground()
	return func() tea.Msg {
		data := theme.DeleteImage(DropPicID)
		if want.cells > 0 {
			data = theme.ImageBetween(theme.Spot{Col: want.col, Row: want.row}, DropPicID,
				theme.DropLine(want.cw, want.ch, want.cells, want.from, c), want.ch/2)
		}
		return tea.Raw(dropPayload{p, data})()
	}
}

// delivered — линия ушла в терминал.
func (p *dropLine) delivered(msg tea.RawMsg) {
	if pl, ok := msg.Msg.(dropPayload); ok && pl.owner == p {
		p.shown, p.busy = p.sent, false
	}
}

// forget — убрать линию из терминала (при выходе).
func (p *dropLine) forget() string {
	if p == nil || (p.shown == dropSpot{} && !p.busy) {
		return ""
	}
	return theme.DeleteImage(DropPicID)
}
