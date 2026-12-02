package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"magicos/internal/theme"
)

// Быстрые метки: 10 слотов, общие для всех холстов. Цифра — прыжок к
// метке, Alt+цифра — поставить или заменить её (сразу, без вопроса). Меню
// B — список слотов: Enter или цифра — прыжок, F — имя, X — очистить
// (вопрос «clear?», потом Enter). Имя по умолчанию — номер слота.

// MarksFile — файл меток, от $XDG_DATA_HOME.
const MarksFile = "magicos/map/marks.json"

// NMarks — сколько слотов: клавиши 1…9 и 0.
const NMarks = 10

// MarkNameMax — длина имени метки, в знаках.
const MarkNameMax = 40

// mark — метка: вид карты и имя ("" — номер слота).
type mark struct {
	Name string `json:"name,omitempty"`
	View view   `json:"view"`
}

// marks — слоты по порядку клавиш 1…9, 0; nil — пустой.
type marks [NMarks]*mark

// dataDir — папка данных: $XDG_DATA_HOME или ~/.local/share.
func dataDir() string {
	base := os.Getenv("XDG_DATA_HOME")
	if !filepath.IsAbs(base) {
		home, err := os.UserHomeDir()
		if err != nil {
			return ""
		}
		base = filepath.Join(home, ".local", "share")
	}
	return base
}

func marksPath() string { return filepath.Join(dataDir(), MarksFile) }

// loadMarks — метки из файла; файла нет — все слоты пустые.
func loadMarks() (marks, error) {
	var ms marks
	data, err := os.ReadFile(marksPath())
	if errors.Is(err, fs.ErrNotExist) {
		return ms, nil
	}
	if err != nil {
		return ms, err
	}
	return ms, json.Unmarshal(data, &ms)
}

// save — метки в файл (атомарно, как настройки).
func (ms marks) save() error {
	data, err := json.MarshalIndent(ms, "", "\t")
	if err != nil {
		return err
	}
	return writeFile(marksPath(), append(data, '\n'))
}

// markSlot — слот клавиши-цифры k ("1"…"9", "0"); false — не цифра.
func markSlot(k string) (int, bool) {
	if len(k) != 1 || k[0] < '0' || k[0] > '9' {
		return 0, false
	}
	if k == "0" {
		return NMarks - 1, true
	}
	return int(k[0] - '1'), true
}

// markKey — клавиша слота i.
func markKey(i int) string { return strconv.Itoa((i + 1) % NMarks) }

// title — имя метки i: своё или номер.
func (ms marks) title(i int) string {
	if ms[i] != nil && ms[i].Name != "" {
		return ms[i].Name
	}
	return markKey(i)
}

// markUI — меню B: ввод имени и вопрос у строки.
type markUI struct {
	editing bool
	text    []rune
	picked  time.Time // когда выбрано поле: каретка сразу гаснет
	ask     string    // "clear?" у выбранного слота; "" — нет
}

// saveMarks — записать метки в фоне.
func (m model) saveMarks() tea.Cmd {
	ms := m.marks
	return func() tea.Msg {
		return marksSavedMsg{ms.save()}
	}
}

// marksSavedMsg — метки записаны (err — не вышло).
type marksSavedMsg struct{ err error }

// markDigit — цифра или Alt+цифра где угодно (кроме текстовых полей):
// прыжок или поставить метку; false — не они.
func (m model) markDigit(k string) (model, tea.Cmd, bool) {
	alt := false
	if s, ok := cutAlt(k); ok {
		k, alt = s, true
	}
	i, ok := markSlot(k)
	if !ok {
		return m, nil, false
	}
	if alt {
		v := m.view
		name := ""
		if m.marks[i] != nil {
			name = m.marks[i].Name // заменяется вид, имя остаётся
		}
		m.marks[i] = &mark{Name: name, View: v}
		m.mk.ask = ""
		return m, m.saveMarks(), true
	}
	if m.marks[i] != nil {
		m = m.jump(m.marks[i].View)
		m.menu = menuNone // прыжок из меню B — меню закрывается
	}
	return m, nil, true
}

// cutAlt — "alt+X" → "X".
func cutAlt(k string) (string, bool) {
	const p = "alt+"
	if len(k) > len(p) && k[:len(p)] == p {
		return k[len(p):], true
	}
	return k, false
}

// marksKey — клавиша в меню B; false — пусть обработает общее меню.
func (m model) marksKey(msg tea.KeyPressMsg, k string) (model, tea.Cmd, bool) {
	i := m.menuSel
	if m.mk.editing {
		switch k {
		case "enter":
			m.mk.editing = false
			if m.marks[i] != nil {
				mk := *m.marks[i]
				mk.Name = string(m.mk.text) // пустое — имя удаляется, снова номер
				m.marks[i] = &mk
				return m, m.saveMarks(), true
			}
			return m, nil, true
		case "esc":
			m.mk.editing = false
			return m, nil, true
		}
		if t, ok := theme.EditText(msg, m.mk.text, MarkNameMax); ok {
			m.mk.text = t
		}
		return m, nil, true // в поле — только поле
	}
	// Вопрос у строки: Enter — да, Esc — только снять, X снова — ничего,
	// любая другая клавиша снимает и работает как обычно.
	if m.mk.ask != "" {
		switch k {
		case "enter":
			m.mk.ask = ""
			m.marks[i] = nil
			return m, m.saveMarks(), true
		case "esc", "backspace":
			m.mk.ask = ""
			return m, nil, true
		case "x":
			return m, nil, true
		}
		m.mk.ask = ""
	}
	switch k {
	case "enter":
		mm, cmd, _ := m.markDigit(markKey(i))
		return mm, cmd, true
	case "f":
		if m.marks[i] != nil {
			m.mk.editing, m.mk.picked = true, time.Now()
			m.mk.text = []rune(m.marks[i].Name)
			return m, m.keepPulsing(), true
		}
		return m, nil, true
	case "x":
		if m.marks[i] != nil {
			m.mk.ask = "clear?"
		}
		return m, nil, true
	}
	if mm, cmd, ok := m.markDigit(k); ok {
		if _, alt := cutAlt(k); !alt {
			// Цифра в меню — пункт меню: прыжок (пустой слот — только
			// курсор на него).
			s, _ := markSlot(k)
			mm.menuSel = s
		}
		return mm, cmd, true
	}
	return m, nil, false
}

// marksItems — пункты меню B: клавиша, имя, ● занят / ○ пуст, зум; у
// выбранного — поле имени или вопрос.
func (m model) marksItems() []menuItem {
	out := make([]menuItem, NMarks)
	for i := range NMarks {
		it := menuItem{key: markKey(i), name: m.marks.title(i)}
		if mk := m.marks[i]; mk != nil {
			it.on = true
			it.note = "z" + strconv.Itoa(mk.View.Zoom)
		} else {
			it.name = "empty"
		}
		if i == m.menuSel && m.menu == menuMarks {
			switch {
			case m.mk.editing:
				it.name, it.field, it.picked, it.note = string(m.mk.text), true, m.mk.picked, ""
			case m.mk.ask != "":
				it.ask, it.note = m.mk.ask, ""
			}
		}
		out[i] = it
	}
	return out
}

// marksHints — подсказки меню B.
func (m model) marksHints() []theme.KeyHint {
	switch {
	case m.mk.editing:
		return []theme.KeyHint{{Key: "enter", Do: "done"}, {Key: "ctrl+⌫", Do: "clear"}, {Key: "esc", Do: "cancel"}}
	case m.mk.ask != "":
		return []theme.KeyHint{{Key: "enter", Do: "clear"}, {Key: "esc", Do: "keep"}}
	}
	return []theme.KeyHint{{Key: "↑↓", Do: "move"}, {Key: "enter", Do: "go"}, {Key: "0-9", Do: "go"},
		{Key: "alt+0-9", Do: "set"}, {Key: "f", Do: "name"}, {Key: "x", Do: "clear"}, {Key: "esc", Do: "close"}}
}

// Быстрые метки на карте: цифра слота в кольце в центре вида метки.
// Зелёная — метка задана, оранжевая — карта сейчас ровно на ней (тогда она
// — в центре прицела). Кольцо — с тёмной обводкой, как прицел, цифра — с
// ореолом, как подписи: читаются и на снимке. Подписи карты их обходят.
const (
	markRingR     = 8.5 // радиус кольца (на клетку 18)
	markRingW     = 1.6 // толщина кольца
	markRingEdge  = 3.4 // толщина тёмной обводки под ним
	markDigitPx   = 12  // высота строки шрифта цифры
	markLabelSlop = 2   // запас вокруг кольца для подписей
)

// markSpot — метка на кадре: пиксель центра, клавиша, текущая ли.
type markSpot struct {
	x, y float64
	key  string
	cur  bool
}

// markSpots — метки ms, попавшие в кадр w×h вида v (с запасом на кольцо).
func markSpots(ms marks, v view, w, h int, k float64) []markSpot {
	var out []markSpot
	r := (markRingR + markRingEdge) * k
	for i, mk := range ms {
		if mk == nil {
			continue
		}
		x, y := framePixel(v, float64(w), float64(h), lonLat{mk.View.Lon, mk.View.Lat})
		if x < -r || y < -r || x > float64(w)+r || y > float64(h)+r {
			continue
		}
		out = append(out, markSpot{x, y, markKey(i), mk.View == v})
	}
	return out
}

// marksFrameKey — метки для ключа кадра: где они (имя не рисуется).
func (m model) marksFrameKey() string {
	var b strings.Builder
	for _, mk := range m.marks {
		if mk != nil {
			fmt.Fprint(&b, mk.View)
		}
		b.WriteByte('|')
	}
	return b.String()
}

// markBoxes — места меток, куда подписи не ставятся.
func markBoxes(spots []markSpot, k float64) []box {
	r := (markRingR + markRingEdge/2 + markLabelSlop) * k
	out := make([]box, len(spots))
	for i, s := range spots {
		out[i] = box{s.x, s.y, r, r, 0}
	}
	return out
}

// drawMarks — метки на картинке кадра img.
func drawMarks(img *image.NRGBA, st theme.Styles, spots []markSpot, k float64) {
	r := markRingR * k
	size := int(2*(r+markRingEdge*k)) + 4
	c := size / 2
	o := float64(c) + 0.5
	for _, s := range spots {
		state := theme.Active
		if s.cur {
			state = theme.Paused
		}
		col := st.Color(state)
		pic := theme.NewPicture(size, size)
		pic.Ring(o, o, r, max(markRingEdge*k, 1), st.Bg)
		pic.Ring(o, o, r, max(markRingW*k, 1), col)
		at := image.Pt(int(s.x)-c, int(s.y)-c)
		draw.Draw(img, image.Rectangle{at, at.Add(image.Pt(size, size))}, pic.Image(), image.Point{}, draw.Over)
		if sp := fixedSprite(s.key, markDigitPx*k, col, st.Map.LabelHalo); sp != nil {
			// По центру самой цифры (нарисованного), а не строки шрифта: у
			// строки снизу — место под хвосты букв.
			ink := inkBox(sp)
			cx, cy := float64(ink.Min.X+ink.Max.X)/2, float64(ink.Min.Y+ink.Max.Y)/2
			p := image.Pt(int(math.Round(o-cx)), int(math.Round(o-cy))).Add(at)
			draw.Draw(img, sp.Rect.Add(p), sp, image.Point{}, draw.Over)
		}
	}
}

// inkBox — где на картинке что-то нарисовано (непрозрачное); пусто — вся.
func inkBox(img *image.NRGBA) image.Rectangle {
	box := image.Rectangle{}
	for y := img.Rect.Min.Y; y < img.Rect.Max.Y; y++ {
		for x := img.Rect.Min.X; x < img.Rect.Max.X; x++ {
			if img.NRGBAAt(x, y).A > 0 {
				box = box.Union(image.Rect(x, y, x+1, y+1))
			}
		}
	}
	if box.Empty() {
		return img.Rect
	}
	return box
}
