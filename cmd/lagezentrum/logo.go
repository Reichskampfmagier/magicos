package main

import (
	"bytes"
	_ "embed"
	"encoding/xml"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"regexp"
	"strconv"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"golang.org/x/image/vector"

	"magicos/internal/logo"
	"magicos/internal/theme"
)

// Логотип Lagezentrum — «/agezentrum» с прорезями, которые растут книзу
// (logo.svg, макет автора «Пустоты растут книзу»). Рисуется из SVG под
// настоящий размер знака в пикселях: картинка kitty (заполнители,
// theme.Pics), как логотип MagicOS на экране входа, и той же ширины, что
// он в том же окне. Цвет — самый яркий серый темы. Без картинок — слово.
//
// Из SVG берётся только то, что в нём есть: контуры букв (M, L, H, Q, Z)
// и прорези — чёрные полосы маски.

//go:embed logo.svg
var logoSVG []byte

// LogoID — первый номер картинок логотипа у терминала.
const LogoID = 0x1A6000

// LogoPad — поле вокруг логотипа в картинке: в долях её высоты.
const LogoPad = 0.04

// pathOp — команда контура: 'M', 'L', 'Q' (p — точки), 'Z'.
type pathOp struct {
	op byte
	p  []float64
}

// svgLogo — разобранный логотип: контуры, прорези (y от, y до) и рамка
// контуров.
type svgLogo struct {
	paths          [][]pathOp
	cuts           [][2]float64
	x0, y0, x1, y1 float64
}

var parsedLogo, parseErr = parseLogo(logoSVG)

var numRe = regexp.MustCompile(`[A-Za-z]|[-+]?(\d+\.?\d*|\.\d+)([eE][-+]?\d+)?`)

// parseLogo — разобрать logo.svg.
func parseLogo(data []byte) (svgLogo, error) {
	l := svgLogo{x0: math.Inf(1), y0: math.Inf(1), x1: math.Inf(-1), y1: math.Inf(-1)}
	dec := xml.NewDecoder(bytes.NewReader(data))
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		el, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		attr := map[string]string{}
		for _, a := range el.Attr {
			attr[a.Name.Local] = a.Value
		}
		switch el.Name.Local {
		case "rect":
			if attr["fill"] != "#000" {
				continue
			}
			y, err1 := strconv.ParseFloat(attr["y"], 64)
			h, err2 := strconv.ParseFloat(attr["height"], 64)
			if err1 != nil || err2 != nil {
				return l, errors.New("logo: bad rect")
			}
			l.cuts = append(l.cuts, [2]float64{y, y + h})
		case "path":
			p, err := parsePath(attr["d"], &l)
			if err != nil {
				return l, err
			}
			l.paths = append(l.paths, p)
		}
	}
	if len(l.paths) == 0 {
		return l, errors.New("logo: no paths")
	}
	return l, nil
}

// parsePath — контур из d: только абсолютные M, L, H, Q, Z (их и пишет
// макет); лишние пары чисел после M — это L.
func parsePath(d string, l *svgLogo) ([]pathOp, error) {
	toks := numRe.FindAllString(d, -1)
	var ops []pathOp
	var cmd byte
	var x, y float64
	add := func(px, py float64) {
		l.x0, l.y0 = min(l.x0, px), min(l.y0, py)
		l.x1, l.y1 = max(l.x1, px), max(l.y1, py)
	}
	for i := 0; i < len(toks); {
		t := toks[i]
		if c := t[0]; (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') {
			cmd = c
			i++
			if cmd == 'Z' {
				ops = append(ops, pathOp{op: 'Z'})
				continue
			}
		}
		need := map[byte]int{'M': 2, 'L': 2, 'H': 1, 'Q': 4}[cmd]
		if need == 0 || i+need > len(toks) {
			return nil, fmt.Errorf("logo: path command %q", string(cmd))
		}
		v := make([]float64, need)
		for j := range v {
			f, err := strconv.ParseFloat(toks[i+j], 64)
			if err != nil {
				return nil, fmt.Errorf("logo: number %q", toks[i+j])
			}
			v[j] = f
		}
		i += need
		switch cmd {
		case 'M':
			ops = append(ops, pathOp{'M', v})
			cmd = 'L'
		case 'L':
			ops = append(ops, pathOp{'L', v})
		case 'H':
			v = []float64{v[0], y}
			ops = append(ops, pathOp{'L', v})
		case 'Q':
			ops = append(ops, pathOp{'Q', v})
			add(v[0], v[1])
			v = v[2:]
		}
		x, y = v[len(v)-2], v[len(v)-1]
		add(x, y)
	}
	return ops, nil
}

// size — рамка логотипа с полем LogoPad.
func (l svgLogo) size() (x0, y0, w, h float64) {
	pad := (l.y1 - l.y0) * LogoPad
	return l.x0 - pad, l.y0 - pad, l.x1 - l.x0 + 2*pad, l.y1 - l.y0 + 2*pad
}

// drawLogo — логотип цветом c в картинке w×h пикселей, по центру.
func drawLogo(c color.Color, w, h int) *image.NRGBA {
	l := parsedLogo
	bx, by, bw, bh := l.size()
	s := min(float64(w)/bw, float64(h)/bh)
	ox, oy := (float64(w)-bw*s)/2, (float64(h)-bh*s)/2
	pt := func(x, y float64) (float32, float32) {
		return float32(ox + (x-bx)*s), float32(oy + (y-by)*s)
	}
	z := vector.NewRasterizer(w, h)
	for _, path := range l.paths {
		open := false
		for _, o := range path {
			switch o.op {
			case 'M':
				if open {
					z.ClosePath()
				}
				z.MoveTo(pt(o.p[0], o.p[1]))
				open = true
			case 'L':
				z.LineTo(pt(o.p[0], o.p[1]))
			case 'Q':
				ax, ay := pt(o.p[0], o.p[1])
				bx, by := pt(o.p[2], o.p[3])
				z.QuadTo(ax, ay, bx, by)
			case 'Z':
				z.ClosePath()
				open = false
			}
		}
		if open {
			z.ClosePath()
		}
	}
	mask := image.NewAlpha(image.Rect(0, 0, w, h))
	z.Draw(mask, mask.Bounds(), image.Opaque, image.Point{})

	r, g, b, _ := c.RGBA()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for py := range h {
		// Прорези: какая доля ряда пикселей в них.
		y0, y1 := by+(float64(py)-oy)/s, by+(float64(py+1)-oy)/s
		cut := 0.0
		for _, c := range l.cuts {
			cut += max(min(y1, c[1])-max(y0, c[0]), 0)
		}
		keep := 1 - min(cut/(y1-y0), 1)
		for px := range w {
			a := float64(mask.AlphaAt(px, py).A) * keep
			if a <= 0 {
				continue
			}
			img.SetNRGBA(px, py, color.NRGBA{uint8(r >> 8), uint8(g >> 8), uint8(b >> 8), uint8(math.Round(a))})
		}
	}
	return img
}

// logoBox — место логотипа в знаках: ширина — как у логотипа MagicOS на
// экране входа в окне шириной width (знак — cw×ch пикселей), высота — по
// пропорциям; выше maxRows — меньше. ok — картинка возможна.
func logoBox(cw, ch, width, maxRows int) (cols, rows int, ok bool) {
	if parseErr != nil || cw <= 0 || ch <= 0 {
		return 0, 0, false
	}
	cols, _, ok = logo.Box(cw, ch, width-4, math.MaxInt) // как у greeter: по 2 знака с боков
	if !ok {
		return 0, 0, false
	}
	_, _, bw, bh := parsedLogo.size()
	rows = int(math.Ceil(float64(cols*cw) * bh / bw / float64(ch)))
	if rows > maxRows {
		rows = maxRows
		cols = int(float64(rows*ch) * bw / bh / float64(cw))
	}
	return cols, rows, rows >= 2 && cols >= 10
}

// logoSpec — картинка логотипа не выше maxRows строк. ok — логотип
// сейчас картинка.
func (m model) logoSpec(maxRows int) (theme.PicSpec, bool) {
	cols, rows, ok := logoBox(m.cw, m.ch, m.width, maxRows)
	if !ok || m.logoPics == nil {
		return theme.PicSpec{}, false
	}
	c := m.st.Gray[3]
	w, h := cols*m.cw, rows*m.ch
	key := fmt.Sprintf("%dx%d %v", w, h, c)
	return theme.PicSpec{Key: key, Cols: cols, Rows: rows, Draw: func() []byte {
		var b bytes.Buffer
		png.Encode(&b, drawLogo(c, w, h))
		return b.Bytes()
	}}, true
}

// logoLines — строки логотипа не выше maxRows: картинка или слово.
func (m model) logoLines(maxRows int) []string {
	if spec, ok := m.logoSpec(maxRows); ok {
		return logo.Placeholders(m.logoPics, spec.Key, spec.Cols, spec.Rows)
	}
	return []string{lipgloss.NewStyle().Foreground(m.st.Gray[3]).Bold(true).Render("Lagezentrum")}
}

// logoShown — логотип сейчас на экране (экран первого входа или «нет
// доступа к архиву»).
func (m model) logoShown() bool { return !m.open && (m.locked || m.setup.shown) }

// BgWait — сколько ждать цвет фона, прежде чем слать логотип с
// запасными цветами.
const BgWait = 300 * time.Millisecond

type bgTimeoutMsg struct{}

func bgTimeout() tea.Cmd {
	return tea.Tick(BgWait, func(time.Time) tea.Msg { return bgTimeoutMsg{} })
}

// syncLogo — передать терминалу картинку логотипа, если её там нет.
// Только когда известен цвет фона: к этому времени программа уже на
// полноэкранном экране, а у kitty картинки обычного и полноэкранного
// экранов разные — отправленная раньше на экране не появится. Заодно
// картинка не рисуется дважды.
func (m model) syncLogo() tea.Cmd {
	if !m.logoShown() || !m.bgKnown {
		return nil
	}
	if spec, ok := m.logoSpec(m.logoRoom()); ok {
		return m.logoPics.Sync([]theme.PicSpec{spec})
	}
	return nil
}
