package theme

import (
	"os"
	"os/exec"
	"strings"
	"sync"

	"golang.org/x/image/font"
	"golang.org/x/image/font/gofont/gomono"
	"golang.org/x/image/font/gofont/gomonobold"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/font/sfnt"
)

// Текст в картинках (подписи на карте) — тем же шрифтом, что и в
// терминале: моноширинный шрифт системы из fontconfig (kitty без своего
// font_family берёт его же). Нет fontconfig или файл не читается — Go Mono.
//
// Размер подбирается под клетку терминала: высота букв с выносными
// (ascent + descent) равна высоте клетки, тогда и ширина знака почти
// совпадает с шириной клетки.

var termFonts struct {
	once          sync.Once
	regular, bold *opentype.Font
	mu            sync.Mutex
	faces         map[faceKey]font.Face
}

type faceKey struct {
	bold bool
	px   float64
}

// loadFont — шрифт по шаблону fontconfig pattern; nil — не вышло.
func loadFont(pattern string) *opentype.Font {
	out, err := exec.Command("fc-match", "-f", "%{file}", pattern).Output()
	if err != nil {
		return nil
	}
	data, err := os.ReadFile(strings.TrimSpace(string(out)))
	if err != nil {
		return nil
	}
	if f, err := opentype.Parse(data); err == nil {
		return f
	}
	if c, err := opentype.ParseCollection(data); err == nil {
		if f, err := c.Font(0); err == nil {
			return f
		}
	}
	return nil
}

func termFontsInit() {
	termFonts.regular = loadFont("monospace")
	termFonts.bold = loadFont("monospace:bold")
	if termFonts.regular == nil {
		termFonts.regular, _ = opentype.Parse(gomono.TTF)
	}
	if termFonts.bold == nil {
		termFonts.bold, _ = opentype.Parse(gomonobold.TTF)
	}
	termFonts.faces = map[faceKey]font.Face{}
}

// TermFace — шрифт терминала (bold — жирный) для строки высотой px
// пикселей: ascent + descent ≈ px. Лица кешируются; nil — шрифта нет.
// Лицо нельзя использовать из двух горутин сразу.
func TermFace(bold bool, px float64) font.Face {
	termFonts.once.Do(termFontsInit)
	f := termFonts.regular
	if bold {
		f = termFonts.bold
	}
	if f == nil || px <= 0 {
		return nil
	}
	termFonts.mu.Lock()
	defer termFonts.mu.Unlock()
	k := faceKey{bold, px}
	if fc, ok := termFonts.faces[k]; ok {
		return fc
	}
	// Размер, при котором ascent + descent = px: мерим на 100.
	probe, err := opentype.NewFace(f, &opentype.FaceOptions{Size: 100, DPI: 72})
	if err != nil {
		return nil
	}
	m := probe.Metrics()
	h := float64(m.Ascent+m.Descent) / 64
	if h <= 0 {
		return nil
	}
	fc, err := opentype.NewFace(f, &opentype.FaceOptions{Size: 100 * px / h, DPI: 72, Hinting: font.HintingFull})
	if err != nil {
		return nil
	}
	termFonts.faces[k] = fc
	return fc
}

// TermHas — есть ли в шрифте терминала (bold — жирном) все знаки text.
// Нет — в картинке вместо знака был бы пустой квадрат: эмодзи и редкое
// письмо терминал берёт из других шрифтов.
func TermHas(bold bool, text string) bool {
	termFonts.once.Do(termFontsInit)
	f := termFonts.regular
	if bold {
		f = termFonts.bold
	}
	if f == nil {
		return false
	}
	var buf sfnt.Buffer
	for _, r := range text {
		if i, err := f.GlyphIndex(&buf, r); err != nil || i == 0 {
			return false
		}
	}
	return true
}
