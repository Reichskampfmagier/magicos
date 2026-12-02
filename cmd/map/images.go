package main

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	_ "image/gif"
	_ "image/jpeg"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	tea "charm.land/bubbletea/v2"
	_ "golang.org/x/image/bmp"
	xdraw "golang.org/x/image/draw"
	_ "golang.org/x/image/tiff"
	_ "golang.org/x/image/webp"

	"magicos/internal/theme"
)

// Картинки точек. F → image: путь к файлу (Tab дописывает по диску, «~» —
// домашняя папка); Enter — файл копируется в images/ холста, точка
// ссылается на копию (исходник можно удалить). Пустой путь — без картинки.
//
// На карте у точки с картинкой вместо значка — миниатюра (thumbs.go).
// F → open — картинка на месте карты, вписанная; Esc, Enter, Backspace —
// назад.
//
// Картинки уменьшаются в фоне (большие фото не морозят окно) и держатся в
// памяти готовыми.

// Номера картинок kitty (цвет заполнителей).
const (
	ViewID = 0x4D0E02 // картинка на месте карты
)

// ImageMaxBytes — картинка больше — не берём.
const ImageMaxBytes = 64 << 20

// imagesDir — папка картинок холста name.
func imagesDir(name string) string { return filepath.Join(canvasesRoot(), name, "images") }

// expandHome — «~/…» → домашняя папка.
func expandHome(p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, strings.TrimPrefix(p, "~"))
		}
	}
	return p
}

// importImage — файл src — копией в images/ холста canvas; имя копии (такое
// уже есть — «имя 2.jpg»…). Не картинка, не файл, слишком большой —
// ошибка.
func importImage(canvas, src string) (string, error) {
	src = expandHome(strings.TrimSpace(src))
	info, err := os.Stat(src)
	switch {
	case err != nil:
		return "", errors.New("no such file")
	case !info.Mode().IsRegular():
		return "", errors.New("not a file")
	case info.Size() > ImageMaxBytes:
		return "", errors.New("file too big")
	}
	b, err := os.ReadFile(src)
	if err != nil {
		return "", err
	}
	if _, _, err := image.DecodeConfig(bytes.NewReader(b)); err != nil {
		return "", errors.New("not an image")
	}
	dir := imagesDir(canvas)
	base := filepath.Base(src)
	ext := filepath.Ext(base)
	stem := strings.TrimSuffix(base, ext)
	name := base
	for i := 2; ; i++ {
		if _, err := os.Stat(filepath.Join(dir, name)); errors.Is(err, os.ErrNotExist) {
			break
		}
		name = fmt.Sprintf("%s %d%s", stem, i, ext)
	}
	return name, writeFile(filepath.Join(dir, name), b)
}

// completePath — дописать путь text по диску: общее начало подходящих
// имён (папка — с «/»); варианты — их имена (не больше 8).
func completePath(text string) (string, []string) {
	full := expandHome(text)
	dir, prefix := filepath.Split(full)
	if dir == "" {
		dir = "."
	}
	es, err := os.ReadDir(dir)
	if err != nil {
		return text, nil
	}
	var names []string
	for _, e := range es {
		n := e.Name()
		if !strings.HasPrefix(n, prefix) || strings.HasPrefix(n, ".") && !strings.HasPrefix(prefix, ".") {
			continue
		}
		if e.IsDir() {
			n += "/"
		}
		names = append(names, n)
	}
	sort.Strings(names)
	if len(names) == 0 {
		return text, nil
	}
	common := names[0]
	for _, n := range names[1:] {
		for !strings.HasPrefix(n, common) {
			common = common[:len(common)-1]
		}
	}
	// Дописываем к тому, что ввели (с «~», если он был).
	out := text[:len(text)-len(prefix)] + common
	if len(names) > 8 {
		names = names[:8]
	}
	return out, names
}

// picState — картинки: готовые (уменьшенные под место), какие грузятся,
// что уже в терминале. Общая для копий модели — под замком.
type picState struct {
	mu      sync.Mutex
	ready   map[string]*image.NRGBA
	loading map[string]bool
	sent    map[uint32]string // номер картинки → её ключ
	errs    map[string]string
}

func newPicState() *picState {
	return &picState{ready: map[string]*image.NRGBA{}, loading: map[string]bool{}, sent: map[uint32]string{}, errs: map[string]string{}}
}

// picKey — картинка file, вписанная в w×h на фоне bg.
func picKey(file string, w, h int) string { return fmt.Sprintf("%s|%dx%d", file, w, h) }

type picMsg struct{ key string }

// loadPic — картинка file, вписанная в w×h посередине, по краям — bg.
func loadPic(file string, w, h int, bg color.Color) (*image.NRGBA, error) {
	f, err := os.Open(file)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	src, _, err := image.Decode(io.LimitReader(f, ImageMaxBytes))
	if err != nil {
		return nil, errors.New("not an image")
	}
	sb := src.Bounds()
	k := min(float64(w)/float64(sb.Dx()), float64(h)/float64(sb.Dy()))
	dw, dh := max(int(float64(sb.Dx())*k), 1), max(int(float64(sb.Dy())*k), 1)
	out := image.NewNRGBA(image.Rect(0, 0, w, h))
	draw.Draw(out, out.Rect, image.NewUniform(bg), image.Point{}, draw.Src)
	at := image.Rect((w-dw)/2, (h-dh)/2, (w-dw)/2+dw, (h-dh)/2+dh)
	xdraw.CatmullRom.Scale(out, at, src, sb, xdraw.Over, nil)
	return out, nil
}

// want — картинка нужна: готова — true; нет — начать грузить (cmd).
func (p *picState) want(key, file string, w, h int, bg color.Color) (*image.NRGBA, tea.Cmd) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if img := p.ready[key]; img != nil {
		return img, nil
	}
	if p.loading[key] || p.errs[key] != "" {
		return nil, nil
	}
	p.loading[key] = true
	return nil, func() tea.Msg {
		img, err := loadPic(file, w, h, bg)
		p.mu.Lock()
		delete(p.loading, key)
		if err != nil {
			p.errs[key] = err.Error()
		} else {
			if len(p.ready) > 16 { // мало кому нужно больше: память
				clear(p.ready)
			}
			p.ready[key] = img
		}
		p.mu.Unlock()
		return picMsg{key}
	}
}

// upload — картинка img под номером id (на место cols×rows), если в
// терминале ещё не она.
func (p *picState) upload(id uint32, key string, img *image.NRGBA, cols, rows int, shm bool) tea.Cmd {
	p.mu.Lock()
	if p.sent[id] == key {
		p.mu.Unlock()
		return nil
	}
	p.sent[id] = key
	p.mu.Unlock()
	if shm {
		if seq, err := theme.ImageVirtualShm(id, cols, rows, img); err == nil {
			return tea.Raw(seq)
		}
	}
	var b bytes.Buffer
	if png.Encode(&b, img) != nil {
		return nil
	}
	return tea.Raw(theme.ImageVirtual(id, cols, rows, b.Bytes()))
}

// errOf — почему картинка key не вышла; "" — вышла или ещё грузится.
func (p *picState) errOf(key string) string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.errs[key]
}

// trunc — строка не длиннее n знаков.
func trunc(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:max(n-1, 0)]) + "…"
}

// syncPics — картинка на месте карты: нужна — загрузить в фоне, готова —
// отдать терминалу.
func (m model) syncPics() tea.Cmd {
	if m.pics == nil || m.gfx.state != gfxOK || m.gfx.cw <= 0 || m.gfx.ch <= 0 || m.cv == nil {
		return nil
	}
	cw, ch := m.gfx.cw, m.gfx.ch
	l := m.layout()
	var cmds []tea.Cmd
	if m.picView != "" {
		cols, rows := l.mapW, min(l.mapH, theme.PlaceholderMax)
		key := picKey(m.picView, cols*cw, rows*ch)
		if img, cmd := m.pics.want(key, m.picView, cols*cw, rows*ch, m.st.Bg); img != nil {
			cmds = append(cmds, m.pics.upload(ViewID, key, img, cols, rows, m.gfx.shm))
		} else {
			cmds = append(cmds, cmd)
		}
	}
	return tea.Batch(cmds...)
}

// openView — картинка выделенной точки на месте карты.
func (m model) openView() model {
	objs := m.propTargets()
	if len(objs) != 1 || objs[0].Image == "" {
		return m
	}
	o := objs[0]
	m.menu = menuNone
	m.picView = filepath.Join(imagesDir(m.cv.name), o.Image)
	return m
}

// viewRows — картинка на месте карты: заполнители; ошибка — словами.
func (m model) viewRows(st theme.Styles, l layout) []string {
	cols, rows := l.mapW, min(l.mapH, theme.PlaceholderMax)
	key := picKey(m.picView, cols*m.gfx.cw, rows*m.gfx.ch)
	if e := m.pics.errOf(key); e != "" {
		return fitRows([]string{" " + st.Error.Render(e)}, l.mapW, l.mapH)
	}
	blank := strings.Repeat(" ", l.mapW)
	out := make([]string, l.mapH)
	for r := range out {
		out[r] = blank
		if r < rows {
			out[r] = theme.PlaceholderRow(ViewID, r, cols)
		}
	}
	return out
}
