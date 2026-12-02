package main

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"magicos/internal/theme"
)

// Антенна — решётчатая мачта в ячейке справа от показаний. Геометрия —
// в координатах поля 120×100 (из прежнего макета), но без земли: мачта стоит на нижнем краю ячейки (низ
// последней строки показаний, link speed) и по высоте занимает её целиком. Ширина ячейки
// подбирается под размер знака: антенна и по знаку воздуха с каждой
// стороны. Вся мачта — цвет состояния.
//   - Излучатель наверху: квадрат — модуль работает, крест — выключен
//     (в том числе аппаратно), «!» — ошибка.
//   - Дуги по бокам: подключено — горит столько, какой уровень сигнала,
//     остальные тёмные; не подключено и подключение — все тёмные;
//     выключено и ошибка — дуг нет.
//   - Подключение — плавная пульсация яркости мачты.
//
// Картинка живёт в ячейках текста (theme.ImageVirtual и заполнители),
// растр — под настоящий размер знака в пикселях. Передаётся терминалу
// только при смене состояния, уровня сигнала, цветов или размера знака.
// Кадры пульсации рисуются заранее, каждый — своей картинкой: на каждом
// шаге меняется только номер картинки у заполнителей.

const (
	antRows = 6 // высота ячейки антенны в строках: radio и показания
	antPad  = 1 // воздух по бокам антенны, в знаках

	// Номера картинок в терминале: antID — антенна, antID+1… — кадры
	// пульсации. Номер — это ещё и цвет заполнителей (24 бита).
	antID = 0xA17E00

	pulseFrames = 16                      // сколько кадров пульсации
	pulsePeriod = 1600 * time.Millisecond // период, как в макете
	pulseLow    = 0.3                     // самая тусклая мачта
)

// Видимая часть антенны в координатах макета: дуги (радиус 30 и
// половина толщины), излучатель и низ ног. Её и вписываем в ячейку.
const (
	fieldX0, fieldX1 = 29.0, 91.0 // дуги слева и справа
	fieldY0, fieldY1 = 8.0, 86.2  // верх дуг и низ ног
)

// antColsDefault — ширина ячейки, когда размер знака неизвестен (крупный глиф).
const antColsDefault = 13

// antCols — ширина ячейки в знаках: антенна во всю высоту (antHeight)
// и antPad знаков воздуха с каждой стороны.
func antCols(cw, ch int) int {
	if cw <= 0 || ch <= 0 {
		return antColsDefault
	}
	n := math.Ceil((fieldX1 - fieldX0) / (fieldY1 - fieldY0) * float64(antHeight(ch)) / float64(cw))
	return min(max(int(n), 7), 15) + 2*antPad
}

// antHeight — высота антенны в пикселях: ячейка целиком.
func antHeight(ch int) int { return antRows * ch }

// fit — масштаб и сдвиг: видимая часть антенны вписана в w×h, низ ног —
// ровно на нижнем крае, по ширине — по центру.
func fit(w, h int) (k, ox, oy float64) {
	k = min(float64(w)/(fieldX1-fieldX0), float64(h)/(fieldY1-fieldY0))
	ox = (float64(w)-(fieldX1-fieldX0)*k)/2 - fieldX0*k
	oy = float64(h) - fieldY1*k
	return k, ox, oy
}

// antView — что показывать в ячейке антенны.
type antView struct {
	graphics bool   // картинкой; иначе — крупным глифом
	id       uint32 // номер картинки
	cols     int    // ширина ячейки в знаках; 0 — antColsDefault
}

func (v antView) width() int {
	if v.cols <= 0 {
		return antColsDefault
	}
	return v.cols
}

// antSpec — какая картинка нужна.
type antSpec struct {
	kind  kind
	lvl   int     // горящих дуг (0 — все тёмные)
	glow  float64 // яркость мачты, 0–1
	w, ch int     // ширина в пикселях и высота знака
	theme theme.Styles
}

// h — высота картинки: ячейка антенны.
func (a antSpec) h() int { return antRows * a.ch }

// key — по нему видно, что картинку надо передать заново.
func (a antSpec) key() string {
	hex := func(c color.Color) string {
		r, g, b, _ := c.RGBA()
		return fmt.Sprintf("%02x%02x%02x", r>>8, g>>8, b>>8)
	}
	return fmt.Sprint(a.kind, a.lvl, a.glow, a.w, a.ch, hex(a.theme.Bg), hex(a.theme.Color(stateOf(a.kind))))
}

func stateOf(k kind) theme.State { return status{kind: k}.state() }

// arcsLit — сколько дуг горит у состояния s при диагностике d.
func arcsLit(s status, d diag, hasDiag bool) int {
	if s.kind != kConnected || !hasDiag || !d.HasRSSI {
		return 0
	}
	return level(d.RSSI)
}

// glowAt — номер кадра пульсации в момент now: яркость идёт от полной
// к pulseLow и обратно плавно (косинус), по часам.
func glowAt(now time.Time) int {
	phase := float64(now.UnixMilli()%pulsePeriod.Milliseconds()) / float64(pulsePeriod.Milliseconds())
	g := (1 + math.Cos(2*math.Pi*phase)) / 2 // 1 → 0 → 1
	return int(math.Round(g * (pulseFrames - 1)))
}

// glowOf — яркость кадра i (0 — тусклый, pulseFrames-1 — полный).
func glowOf(i int) float64 { return pulseLow + (1-pulseLow)*float64(i)/(pulseFrames-1) }

// antennaImage рисует антенну.
func antennaImage(a antSpec) *image.NRGBA {
	st := a.theme
	p := theme.NewPicture(a.w, a.h())
	// Антенна — во всю высоту, по ширине по центру: картинка шире её на
	// antPad знаков с каждой стороны (antCols).
	k, ox, oy := fit(a.w, antHeight(a.ch))
	x := func(v float64) float64 { return ox + v*k }
	y := func(v float64) float64 { return oy + v*k }
	ln := func(x1, y1, x2, y2, w float64, c color.Color) { p.Line(x(x1), y(y1), x(x2), y(y2), w*k, 0, c) }

	col := theme.Mix(st.Bg, st.Color(stateOf(a.kind)), a.glow)

	// Мачта: ноги, верх, крестовые раскосы и перекладины.
	xL := func(v float64) float64 { return 48 + (86-v)*9/46 }
	xR := func(v float64) float64 { return 72 - (86-v)*9/46 }
	lv := []float64{86, 71, 56, 40}
	ln(48, 86, 57, 40, 2, col)
	ln(72, 86, 63, 40, 2, col)
	ln(57, 40, 63, 40, 1.5, col)
	for i := 0; i < len(lv)-1; i++ {
		a, b := lv[i], lv[i+1]
		ln(xL(a), a, xR(b), b, 1, col)
		ln(xR(a), a, xL(b), b, 1, col)
		if i > 0 {
			ln(xL(a), a, xR(a), a, 1, col)
		}
	}
	ln(60, 40, 60, 31, 2, col) // штырь

	// Излучатель.
	switch a.kind {
	case kOff, kHardOff:
		ln(56, 22, 64, 30, 2, col)
		ln(64, 22, 56, 30, 2, col)
	case kFailed:
		// «!» как в макете (кегль 16 по центру в 60, 23): черта и точка.
		ln(60, 17.4, 60, 25, 2, col)
		disc(p, x(60), y(27.6), 1.25*k, col)
	default:
		rect(p, x(57), y(23), x(63), y(29), col)
	}

	// Дуги — только когда модуль работает.
	if a.kind <= kDisconnecting {
		dark := st.Faint(st.Gray[2])
		for i, r := range []float64{9, 16, 23, 30} {
			c := dark
			if i < a.lvl {
				c = st.Color(stateOf(a.kind)) // дуги не пульсируют: при подключении они тёмные
			}
			arc(p, x(60), y(26), r*k, 2*k, -35, 35, c)
			arc(p, x(60), y(26), r*k, 2*k, 145, 215, c)
		}
	}
	return p.Image()
}

// rect — залитый прямоугольник с гладкими краями.
func rect(p *theme.Picture, x0, y0, x1, y1 float64, c color.Color) {
	cov := func(v, a, b float64) float64 { return min(max(min(v-a, b-v)+0.5, 0), 1) }
	p.Fill(x0-1, y0-1, x1+1, y1+1, c, func(x, y float64) float64 { return cov(x, x0, x1) * cov(y, y0, y1) })
}

// disc — залитый круг.
func disc(p *theme.Picture, cx, cy, r float64, c color.Color) {
	p.Fill(cx-r-1, cy-r-1, cx+r+1, cy+r+1, c, func(x, y float64) float64 {
		return min(max(r+0.5-math.Hypot(x-cx, y-cy), 0), 1)
	})
}

// arc — дуга окружности радиуса r толщиной w от угла a1 до a2 (градусы,
// по часовой, 0 — вправо), с прямыми концами.
func arc(p *theme.Picture, cx, cy, r, w, a1, a2 float64, c color.Color) {
	mid, half := (a1+a2)/2*math.Pi/180, (a2-a1)/2*math.Pi/180
	p.Fill(cx-r-w, cy-r-w, cx+r+w, cy+r+w, c, func(x, y float64) float64 {
		d := math.Hypot(x-cx, y-cy)
		ang := math.Remainder(math.Atan2(y-cy, x-cx)-mid, 2*math.Pi)
		end := (half - math.Abs(ang)) * d // до конца дуги вдоль неё, в пикселях
		return theme.Edge(math.Abs(d-r), w/2) * min(max(end+0.5, 0), 1)
	})
}

func encode(img image.Image) []byte {
	var b bytes.Buffer
	png.Encode(&b, img)
	return b.Bytes()
}

// antenna — картинки антенны у терминала.
//
// У каждой разной картинки (состояние, уровень, кадр пульсации, размер)
// свой номер, и передаётся она один раз. Заменять картинку под тем же
// номером нельзя: kitty перерисовывает картинку под заполнителями только
// в строках, где изменился текст (kitty/screen.c, screen_update_cell_data),
// а заполнители при этом прежние — на экране осталась бы старая вышка.
// Новый номер меняет цвет заполнителей, строки меняются, и kitty их
// перерисовывает.
//
// И номер появляется в кадре только после того, как сама картинка ушла
// в терминал (delivered): иначе kitty нарисует строку раньше картинки
// и больше к ней не вернётся. До того в ячейке — прежняя картинка.
//
// Общее для всех копий модели (Bubble Tea копирует модель по значению).
type antenna struct {
	graphics bool // терминал умеет картинки
	cw, ch   int  // размер знака в пикселях

	ids     map[string]uint32 // key картинки → её номер
	next    uint32            // следующий свободный номер
	sent    map[uint32]bool   // картинка уже в терминале
	pending map[uint32]bool   // картинка рисуется или в пути
	shown   uint32            // последний показанный номер; 0 — ещё ни одного
}

func newAntenna() *antenna {
	a := &antenna{graphics: theme.GraphicsOK()}
	a.reset()
	a.measure()
	return a
}

func (a *antenna) reset() {
	a.ids, a.sent, a.pending = map[string]uint32{}, map[uint32]bool{}, map[uint32]bool{}
	if a.next == 0 {
		a.next = antID
	}
}

// measure узнаёт размер знака заново (шрифт могли увеличить).
func (a *antenna) measure() { a.cw, a.ch = theme.CellSize() }

// ok — картинкой рисовать можно.
func (a *antenna) ok() bool { return a.graphics && a.cw > 0 && a.ch > 0 }

// cols — ширина ячейки антенны в знаках.
func (a *antenna) cols() int {
	if !a.ok() {
		return antColsDefault
	}
	return antCols(a.cw, a.ch)
}

// want — картинки, нужные для состояния s: одна или кадры пульсации.
func (a *antenna) want(st theme.Styles, s status, d diag, hasDiag bool) []antSpec {
	base := antSpec{kind: s.kind, lvl: arcsLit(s, d, hasDiag), glow: 1, w: a.cols() * a.cw, ch: a.ch, theme: st}
	if !s.blinking() {
		return []antSpec{base}
	}
	frames := make([]antSpec, pulseFrames)
	for i := range frames {
		frames[i] = base
		frames[i].glow = glowOf(i)
	}
	return frames
}

// id — номер картинки spec (новой — следующий свободный).
func (a *antenna) id(spec antSpec) uint32 {
	k := spec.key()
	id, ok := a.ids[k]
	if !ok {
		id = a.next
		a.next++
		a.ids[k] = id
	}
	return id
}

// view — что показать в ячейке для состояния s в момент now: нужная
// картинка, если она уже у терминала, иначе прежняя.
func (a *antenna) view(st theme.Styles, s status, d diag, hasDiag bool, now time.Time) antView {
	if !a.ok() {
		return antView{}
	}
	specs := a.want(st, s, d, hasDiag)
	spec := specs[0]
	if len(specs) > 1 {
		spec = specs[glowAt(now)]
	}
	if id := a.id(spec); a.sent[id] {
		a.shown = id
	}
	if a.shown == 0 {
		return antView{} // ни одной картинки ещё нет — пока крупный глиф
	}
	return antView{graphics: true, id: a.shown, cols: a.cols()}
}

// antPayload — картинки антенны для терминала. Печатает их Bubble Tea
// (tea.Raw), а потом то же сообщение приходит в Update — значит, они уже
// в выводе (delivered).
type antPayload struct {
	ids  []uint32
	data string
}

func (p antPayload) String() string { return p.data }

// sync — команда передать терминалу нужные картинки, которых у него ещё
// нет; nil — всё уже там или в пути. Рисует и сжимает в фоне.
func (a *antenna) sync(st theme.Styles, s status, d diag, hasDiag bool) tea.Cmd {
	if !a.ok() {
		return nil
	}
	cols := a.cols()
	todo := map[uint32]antSpec{}
	for _, spec := range a.want(st, s, d, hasDiag) {
		if id := a.id(spec); !a.sent[id] && !a.pending[id] {
			a.pending[id] = true
			todo[id] = spec
		}
	}
	if len(todo) == 0 {
		return nil
	}
	return func() tea.Msg {
		var p antPayload
		var b strings.Builder
		for id, spec := range todo {
			b.WriteString(theme.ImageVirtual(id, cols, antRows, encode(antennaImage(spec))))
			p.ids = append(p.ids, id)
		}
		p.data = b.String()
		return tea.Raw(p)()
	}
}

// delivered — сообщение tea.Raw дошло до Update: если это картинки
// антенны, они уже у терминала.
func (a *antenna) delivered(msg tea.RawMsg) {
	p, ok := msg.Msg.(antPayload)
	if !ok {
		return
	}
	for _, id := range p.ids {
		a.sent[id], a.pending[id] = true, false
	}
}

// forget — убрать все картинки антенны из терминала (при выходе).
func (a *antenna) forget() string {
	var b strings.Builder
	for _, id := range a.ids {
		b.WriteString(theme.DeleteImage(id))
	}
	return b.String()
}

// antennaCell — строка row ячейки антенны шириной w.
func antennaCell(st theme.Styles, s status, av antView, row, w int) string {
	if av.graphics {
		return theme.PlaceholderRow(av.id, row, w)
	}
	// Без графики — крупный глиф состояния по центру.
	top := (antRows - theme.BigGlyphH) / 2
	if row < top || row >= top+theme.BigGlyphH {
		return strings.Repeat(" ", w)
	}
	left := (w - theme.BigGlyphW) / 2
	g := lipgloss.NewStyle().Foreground(st.Color(s.state())).Render(theme.BigGlyph(s.glyph())[row-top])
	return strings.Repeat(" ", left) + g + strings.Repeat(" ", w-left-theme.BigGlyphW)
}
