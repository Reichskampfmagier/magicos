package main

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"strings"
	"sync"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"golang.org/x/image/font"
	"golang.org/x/image/math/fixed"

	"github.com/charmbracelet/x/ansi"

	"magicos/internal/theme"
)

// Заголовки настоящим размером. Строки терминала одной высоты, поэтому
// крупный заголовок — картинка шрифтом терминала на две строки (Unicode
// placeholders kitty, как метки дерева): она — часть кадра и прокручивается
// вместе с текстом.
//
// Сам заголовок остаётся строкой Neovim. Neovim (format.lua) помечает его
// клетки уровнем и оставляет под ним пустые строки — место под крупный вид;
// Lagezentrum находит такие места в сетке и рисует поверх. Метка уровня —
// цвет подчёркивания (sp) без самого подчёркивания: его не видно, а приходит
// он вместе с клетками, и вид не расходится с текстом ни в одном кадре.
//
// Обычным жирным заголовок остаётся, когда картинка невозможна или мешает:
// терминал без графики, картинка ещё в пути, знака нет в шрифте, часть
// заголовка за краем экрана, на нём выделение, найденное или (в write) курсор.

// HeadScales — во сколько раз заголовок крупнее текста: #, ##, ###, ####.
// ##### и ###### — обычного размера (жирный и он же тусклее). Больше 2 не
// влезет: под строку заголовка отведено две строки.
var HeadScales = []float64{2, 1.7, 1.45, 1.2}

// HeadPicID — первый номер картинок заголовков у терминала.
const HeadPicID = 0x1B0000

// HeadPicsMax — сколько картинок держать у терминала. Больше — самые
// давние, которых нет рядом с экраном, убираются.
const HeadPicsMax = 300

// headMark + уровень — sp клеток заголовка, headPad — пустых строк под ним.
const (
	headMark = 0x010100
	headPad  = headMark + 0x0F
)

// headLevel — уровень заголовка клетки с оформлением a; 0 — не заголовок.
func headLevel(a hlAttr) int {
	if n := a.sp - headMark; n >= 1 && n <= len(HeadScales) {
		return n
	}
	return 0
}

// headChar — знак заголовка: ширина в клетках обычного текста и своя
// клетка сетки (row -1 — её нет: пробел на месте переноса).
type headChar struct {
	text     string
	w        int
	row, col int
}

// bigHead — место крупного заголовка в сетке: строки row..row+rows-1.
type bigHead struct {
	row, rows, level int
	chars            []headChar
	lines            [][2]int // знаки каждой крупной строки: [от, до)
}

func (b bigHead) scale() float64 { return HeadScales[b.level-1] }

// text — крупная строка i.
func (b bigHead) text(i int) string {
	var s strings.Builder
	for _, c := range b.chars[b.lines[i][0]:b.lines[i][1]] {
		s.WriteString(c.text)
	}
	return s.String()
}

// headChars — знаки заголовка text; пробелы подряд — один, по краям — нет.
func headChars(text string) []headChar {
	var out []headChar
	for _, r := range strings.Join(strings.Fields(text), " ") {
		out = append(out, headChar{text: string(r), w: ansi.StringWidth(string(r)), row: -1})
	}
	return out
}

// wrapHead — переносы по словам, строка не шире width клеток обычного
// текста. Слово длиннее строки режется. Так же считает format.lua (wrap):
// от числа строк зависит место под заголовком.
func wrapHead(chars []headChar, width int) [][2]int {
	var out [][2]int
	for i := 0; i < len(chars); {
		if chars[i].text == " " {
			i++
			continue
		}
		w, j, space := 0, i, -1
		for j < len(chars) && w+chars[j].w <= width {
			if chars[j].text == " " {
				space = j
			}
			w += chars[j].w
			j++
		}
		switch {
		case j == len(chars):
		case chars[j].text == " ":
		case space > i:
			j = space
		case j == i:
			j++ // широкий знак в очень узкой строке
		}
		out = append(out, [2]int{i, j})
		i = j
	}
	return out
}

// headWidth — сколько клеток обычного текста влезает в крупную строку.
func headWidth(w, level int) int { return max(int(float64(w)/HeadScales[level-1]), 1) }

// heads — места крупных заголовков в сетке шириной w и высотой h. busy —
// фоны, под которыми заголовок остаётся обычным (выделение, поиск).
func (s *screen) heads(w, h int, busy map[int]bool) []bigHead {
	first := func(r int) hlAttr {
		if r < 0 || r >= h || r >= len(s.cells) || len(s.cells[r]) == 0 {
			return plainAttr()
		}
		a, ok := s.attrs[s.cells[r][0].hl]
		if !ok {
			return plainAttr()
		}
		return a
	}
	var out []bigHead
	for r := 0; r < min(h, len(s.cells)); r++ {
		level := headLevel(first(r))
		if level == 0 {
			continue
		}
		b := bigHead{row: r, level: level}
		ok := true
		for ; headLevel(first(r)) == level; r++ {
			line := s.cells[r]
			end := 0
			for col := 0; col < min(w, len(line)); col++ {
				a, known := s.attrs[line[col].hl]
				if !known || headLevel(a) != level {
					// Клетка другого вида посреди заголовка: выделение, поиск.
					if strings.TrimSpace(line[col].text) != "" || busy[a.bg] {
						ok = false
					}
					continue
				}
				if busy[a.bg] || a.reverse {
					ok = false
				}
				if line[col].text == "" { // вторая половина широкого знака
					if n := len(b.chars); n > 0 {
						b.chars[n-1].w = 2
					}
					end = col + 1
					continue
				}
				text := line[col].text
				if text == " " && (len(b.chars) == 0 || b.chars[len(b.chars)-1].text == " ") {
					continue
				}
				b.chars = append(b.chars, headChar{text, 1, r, col})
				end = col + 1
			}
			// Строка перенесена по слову — на месте переноса пробел.
			if n := len(b.chars); n > 0 && end < w && b.chars[n-1].text != " " {
				b.chars = append(b.chars, headChar{" ", 1, -1, 0})
			}
		}
		for first(r).sp == headPad {
			r++
		}
		b.rows = r - b.row
		r-- // цикл шагнёт сам
		for n := len(b.chars); n > 0 && b.chars[n-1].text == " "; n-- {
			b.chars = b.chars[:n-1]
		}
		b.lines = wrapHead(b.chars, headWidth(w, level))
		if ok && len(b.lines) > 0 && 2*len(b.lines) <= b.rows {
			out = append(out, b)
		}
	}
	return out
}

// headPics — картинки заголовков у терминала; общие для копий модели.
type headPics struct {
	pics *theme.Pics
	used map[string]int // ключ → когда в последний раз был нужен
	turn int
}

func newHeadPics() *headPics {
	return &headPics{pics: theme.NewPics(HeadPicID), used: map[string]int{}}
}

// nvimHeadsMsg — заголовки на экране и рядом (format.lua): их картинки
// готовятся заранее, до прокрутки.
type nvimHeadsMsg []headText

type headText struct {
	level int
	text  string
}

// bigHeads — рисовать ли заголовки крупно: терминал показывает картинки,
// известны фон и размер клетки.
func (m model) bigHeads() bool { return m.cw > 0 && m.ch > 0 && m.bgKnown && m.headPics != nil }

// headsOn — заголовки, которые сейчас видны картинками.
func (m model) headsOn(l layout) []bigHead {
	if !m.bigHeads() || m.scr == nil || m.file == "" || l.small {
		return nil
	}
	var out []bigHead
	for _, b := range m.scr.heads(l.textW, l.h, m.busyBg()) {
		ready := true
		for i := range b.lines {
			ready = ready && m.headPics.pics.Sent(m.headKey(b.level, b.text(i)))
		}
		if ready {
			out = append(out, b)
		}
	}
	return out
}

// busyBg — фоны выделения и поиска (hlGroups).
func (m model) busyBg() map[int]bool {
	out := map[int]bool{}
	for _, c := range []color.Color{m.st.ListSelBg, m.st.SelBg} {
		r, g, b, _ := c.RGBA()
		out[int(r>>8)<<16|int(g>>8)<<8|int(b>>8)] = true
	}
	return out
}

func (m model) headKey(level int, text string) string {
	return fmt.Sprint("head", m.cw, m.ch, m.st.Gray[3], level, text)
}

// headCols — ширина картинки в клетках.
func headCols(chars []headChar, level int) int {
	w := 0
	for _, c := range chars {
		w += c.w
	}
	return int(math.Ceil(float64(w) * HeadScales[level-1]))
}

// syncHeads — передать терминалу картинки заголовков, которых у него нет, и
// убрать лишние. Базу закрыли — убрать все: в них текст заметок.
func (m model) syncHeads() tea.Cmd {
	p := m.headPics
	if p == nil {
		return nil
	}
	if m.ed != nil && m.open {
		m.ed.setBig(m.bigHeads())
	}
	if !m.open || !m.bigHeads() {
		return p.drop(func(string) bool { return true })
	}
	l := m.layout()
	if l.small || m.scr == nil {
		return nil
	}
	p.turn++
	var specs []theme.PicSpec
	add := func(level int, chars []headChar) {
		b := bigHead{level: level, lines: [][2]int{{0, len(chars)}}, chars: chars}
		text := b.text(0)
		if !theme.TermHas(true, text) {
			return
		}
		key := m.headKey(level, text)
		p.used[key] = p.turn
		cw, ch, fg, cols := m.cw, m.ch, m.st.Gray[3], headCols(chars, level)
		specs = append(specs, theme.PicSpec{Key: key, Cols: cols, Rows: 2,
			Draw: func() []byte { return drawHead(chars, HeadScales[level-1], cols, cw, ch, fg) }})
	}
	if m.file != "" {
		for _, b := range m.scr.heads(l.textW, l.h, nil) {
			for _, x := range b.lines {
				add(b.level, b.chars[x[0]:x[1]])
			}
		}
		for _, h := range m.nearHeads {
			if h.level < 1 || h.level > len(HeadScales) {
				continue
			}
			chars := headChars(h.text)
			for _, x := range wrapHead(chars, headWidth(l.textW, h.level)) {
				add(h.level, chars[x[0]:x[1]])
			}
		}
	}
	var old tea.Cmd
	if len(p.used) > HeadPicsMax {
		old = p.drop(func(k string) bool { return p.used[k] < p.turn })
	}
	return tea.Batch(old, p.pics.Sync(specs))
}

// drop — убрать у терминала картинки, для ключа которых which — да.
// Картинки в пути остаются до следующего раза.
func (p *headPics) drop(which func(key string) bool) tea.Cmd {
	var keys []string
	for k := range p.used {
		if which(k) && p.pics.Sent(k) {
			keys = append(keys, k)
			delete(p.used, k)
		}
	}
	if len(keys) == 0 {
		return nil
	}
	return tea.Raw(p.pics.Drop(keys))
}

// headFont — лицо шрифта нельзя использовать из двух горутин сразу.
var headFont sync.Mutex

// drawHead — крупная строка картинкой PNG cols×2 клетки cw×ch цветом fg. Буквы
// стоят по сетке, как в терминале, и прижаты к низу: заголовок ближе к
// своему тексту, чем к тому, что над ним.
func drawHead(chars []headChar, scale float64, cols, cw, ch int, fg color.Color) []byte {
	img := image.NewNRGBA(image.Rect(0, 0, cols*cw, 2*ch))
	headFont.Lock()
	defer headFont.Unlock()
	if face := theme.TermFace(true, math.Round(scale*float64(ch))); face != nil {
		d := font.Drawer{Dst: img, Src: image.NewUniform(fg), Face: face}
		y := fixed.I(2*ch) - face.Metrics().Descent
		x := 0
		for _, c := range chars {
			d.Dot = fixed.Point26_6{X: fixed.Int26_6(math.Round(float64(x*cw) * scale * 64)), Y: y}
			d.DrawString(c.text)
			x += c.w
		}
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		return nil
	}
	return b.Bytes()
}

// drawHeads — крупные заголовки поверх строк сетки rows шириной w.
func (m model) drawHeads(l layout, rows []string) {
	for _, b := range m.headsOn(l) {
		for i := range b.rows {
			rows[b.row+i] = strings.Repeat(" ", l.textW)
		}
		for i, x := range b.lines {
			cols := headCols(b.chars[x[0]:x[1]], b.level)
			id := m.headPics.pics.ID(m.headKey(b.level, b.text(i)))
			for j := range 2 {
				rows[b.row+2*i+j] = theme.PlaceholderRow(id, j, cols) + strings.Repeat(" ", max(l.textW-cols, 0))
			}
		}
	}
}

// headCell — где на экране клетка (row, col) сетки: на крупном заголовке —
// у своей буквы, в нижней из двух её строк.
func (m model) headCell(l layout, row, col int) (int, int) {
	for _, b := range m.headsOn(l) {
		if row < b.row || row >= b.row+b.rows {
			continue
		}
		for i, x := range b.lines {
			at := 0
			for _, c := range b.chars[x[0]:x[1]] {
				if c.row == row && (c.col == col || c.w == 2 && c.col+1 == col) {
					return b.row + 2*i + 1, int(float64(at) * b.scale())
				}
				at += c.w
			}
		}
	}
	return row, col
}

// gridCell — обратное: какая клетка сетки под мышью в клетке (row, col)
// колонки текста.
func (m model) gridCell(l layout, row, col int) (int, int) {
	for _, b := range m.headsOn(l) {
		if row < b.row || row >= b.row+b.rows {
			continue
		}
		x := b.lines[min((row-b.row)/2, len(b.lines)-1)]
		at := 0
		for _, c := range b.chars[x[0]:x[1]] {
			at += c.w
			if c.row >= 0 && float64(max(col, 0)) < float64(at)*b.scale() {
				return c.row, c.col
			}
		}
		last := b.chars[x[1]-1]
		return last.row, last.col + last.w // правее текста — за последней буквой
	}
	return row, col
}

// setBig — сказать Neovim, оставлять ли место под крупные заголовки.
func (e *editor) setBig(on bool) {
	if e.big == on {
		return
	}
	e.big = on
	scales := []float64{}
	if on {
		scales = HeadScales
	}
	e.lua("lagezentrum_big(...)", scales)
}

// parseHeads — список заголовков из уведомления Neovim.
func parseHeads(v any) nvimHeadsMsg {
	list, _ := v.([]any)
	var out nvimHeadsMsg
	for _, it := range list {
		if h, ok := it.([]any); ok && len(h) == 2 {
			if text := toStr(h[1]); utf8.ValidString(text) {
				out = append(out, headText{toInt(h[0]), text})
			}
		}
	}
	return out
}
