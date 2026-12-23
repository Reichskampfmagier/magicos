package main

import (
	"fmt"
	"image/color"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"magicos/internal/theme"
)

// Метки в строках дерева. Слева — поле в две клетки, в нём одно из трёх, по
// старшинству: «>>» — сюда отпустят перетаскиваемое, «>» — курсор, ⧐ —
// открытый файл. Перед именем — ещё две: треугольник у папки (тусклее
// имени), ↑ у слоя (к файлу над ним).
//
// Каждая метка — картинка kitty на две клетки (theme.FoldMark, Chevron,
// UpArrow, OpenMark): знаки из шрифта мелкие и разной величины. Картинки
// передаются терминалу один раз на размер клетки и цвет; пока их нет или
// терминал не kitty — знаком.

// TreeGutter — поле слева от строк дерева.
const TreeGutter = 2

// mark — метка строки.
type mark int

const (
	markFolded mark = iota
	markUnfolded
	markCursor
	markMove
	markLayer
	markOpen
	nMarks
)

// glyph — метка знаком.
func (k mark) glyph() string {
	return [nMarks]string{theme.GlyphFolded, theme.GlyphUnfolded, theme.GlyphRight,
		theme.GlyphMove, theme.GlyphUp, theme.GlyphOpenFile}[k]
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
	for k := range nMarks {
		for _, s := range []lipgloss.Style{m.st.List.File, m.cursorStyle(m.st), m.st.Row, m.st.Header, m.st.Dim} {
			fg := s.GetForeground()
			specs = append(specs, theme.PicSpec{Key: m.markKey(k, fg), Cols: 2, Rows: 1,
				Draw: func() []byte { return k.draw(cw, ch, fg) }})
		}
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
	gutter, before := s.Render(strings.Repeat(" ", TreeGutter)), s.Render("  ")
	switch d := m.dropTo(); {
	case d.kind == dropInto && d.path == r.path:
		gutter = m.markCells(markMove, s)
	case cursor:
		gutter = m.markCells(markCursor, s)
	case m.isOpen(r):
		gutter = m.markCells(markOpen, s)
	}
	switch {
	case r.e.dir:
		k := markFolded
		if m.tree.open[r.path] {
			k = markUnfolded
		}
		before = m.markCells(k, m.foldStyle(s))
	case r.layer:
		before = m.markCells(markLayer, s)
	}
	return gutter + s.Render(strings.Repeat("  ", r.depth)) + before
}

// foldStyle — треугольник папки в строке стиля s: тусклее имени, фон
// строки.
func (m model) foldStyle(s lipgloss.Style) lipgloss.Style {
	return s.Foreground(m.st.Header.GetForeground())
}

// isOpen — файл строки r сейчас открыт в текущей вкладке.
func (m model) isOpen(r treeRow) bool { return m.file != "" && !r.e.dir && r.path == m.file }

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
	if r.path == t.press {
		return dropPlace{} // на своём месте
	}
	if t.alt {
		if from, parent, ok := m.nestAt(t.press, i); ok && from != parent {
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
	return dropSpot{row: row, col: 1, cells: l.treeW, from: min(TreeGutter+2*d.depth, l.treeW-1), cw: m.cw, ch: m.ch}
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
