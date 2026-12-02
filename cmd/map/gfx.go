package main

import (
	"bytes"
	"fmt"
	"image/png"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"

	"magicos/internal/theme"
)

// Графика kitty. Карта — картинка в клетках текста (Unicode placeholders,
// theme.PlaceholderCells): заполнители — обычный текст кадра, поэтому
// рамка, меню и подсказки поверх карты её не ломают.
//
//  1. При запуске терминала спрашивают, умеет ли он картинки и читает ли
//     общую память (theme.GraphicsQuery). Не ответил за GfxWait — нет.
//  2. Размер клетки в пикселях — из ioctl, а если там 0 — вопросом
//     терминалу (theme.RequestCellSize).
//  3. Кадр рисуется в фоне под место карты: столько клеток, сколько у
//     карты, по пикселю картинки на пиксель экрана. Передаётся через
//     общую память, если терминал её читает, иначе PNG в потоке.
//  4. У каждого кадра свой номер: заменить картинку под тем же номером
//     нельзя (kitty не перерисует то, что уже под заполнителями). Пока
//     новый в пути, видно прежний; дошёл — прежний удаляется.

const (
	// GfxWait — сколько ждать ответа терминала о картинках.
	GfxWait = time.Second
	// DeleteAfter — через сколько после нового кадра удалять прежний.
	DeleteAfter = 200 * time.Millisecond
)

// Номера картинок: вопросы (QueryID и QueryID+1) и кадры (от FirstFrame).
// Номер — 24-битный цвет заполнителей.
const (
	QueryID    = 0x4D0F00
	FirstFrame = 0x4D1000
)

type gfxState int

const (
	gfxChecking gfxState = iota // спросили, ждём ответа
	gfxNone                     // терминал картинок не умеет: текстовый режим
	gfxOK
)

// frame — кадр карты у терминала: номер, ключ (из чего нарисован) и
// место в клетках.
type frame struct {
	id         uint32
	key        string
	cols, rows int
	v          view // что на нём
}

// gfx — состояние графики.
type gfx struct {
	state   gfxState
	direct  bool // ответил «OK» на пробную картинку
	shm     bool // читает общую память
	cw, ch  int  // клетка в пикселях; 0 — ещё не знаем
	next    uint32
	shown   frame     // на экране
	pending frame     // рисуется или в пути; id 0 — нет
	asked   bool      // спросили размер клетки у терминала
	started time.Time // когда начат последний кадр
	waiting bool      // следующий кадр отложен до frameTickMsg
}

// frameTickMsg — отложенному кадру пора (см. syncFrame).
type frameTickMsg struct{}

type (
	gfxTimeoutMsg struct{}
	frameErrMsg   struct {
		f   frame
		err error
	}
)

// framePayload — кадр для терминала (tea.Raw). Bubble Tea печатает его,
// потом то же сообщение приходит в Update: кадр уже у терминала.
type framePayload struct {
	f   frame
	seq string
}

func (p framePayload) String() string { return p.seq }

// probe — спросить терминал о картинках и общей памяти.
func probe() tea.Msg {
	shm := theme.ShmName("probe")
	if theme.WriteShm(shm, theme.ShmProbePixel) != nil {
		shm = ""
	}
	return tea.Raw(theme.GraphicsQuery(QueryID, shm))()
}

func gfxTimeout() tea.Cmd {
	return tea.Tick(GfxWait, func(time.Time) tea.Msg { return gfxTimeoutMsg{} })
}

// gfxUpdate — сообщения графики; ok — сообщение её.
func (m model) gfxUpdate(msg tea.Msg) (model, tea.Cmd, bool) {
	g := &m.gfx
	switch msg := msg.(type) {
	case uv.KittyGraphicsEvent:
		good := string(msg.Payload) == "OK"
		switch msg.Options.ID {
		case QueryID:
			g.direct = good
		case QueryID + 1:
			g.shm = good
		}
		return m, nil, true

	case uv.PrimaryDeviceAttributesEvent, gfxTimeoutMsg:
		if g.state == gfxChecking {
			// DA1 пришёл после ответов о картинках: кто не ответил, не умеет.
			g.state = gfxNone
			if g.direct {
				g.state = gfxOK
			}
			theme.RemoveShm(theme.ShmName("probe")) // если терминал его не забрал
		}
		m, cmd := m.syncFrame()
		return m, cmd, true

	case uv.CellSizeEvent:
		g.cw, g.ch = msg.Width, msg.Height
		m, cmd := m.syncFrame()
		return m, cmd, true

	case tea.RawMsg:
		p, ok := msg.Msg.(framePayload)
		if !ok {
			return m, nil, false
		}
		g.pending = frame{}
		var del string
		if want, ok := m.wantFrame(); ok && want.key == p.f.key {
			del, g.shown = deleteFrame(g.shown), p.f
		} else {
			del = deleteFrame(p.f) // пока рисовался, место изменилось
		}
		m, cmd := m.syncFrame()
		if del != "" {
			// Не сразу: сначала на экран должен лечь кадр с новым номером,
			// иначе на миг мелькнёт пустое место.
			cmd = tea.Batch(cmd, tea.Tick(DeleteAfter, func(time.Time) tea.Msg { return tea.Raw(del)() }))
		}
		return m, cmd, true

	case frameTickMsg: // отложенный кадр (тащат вершину)
		g.waiting = false
		m, cmd := m.syncFrame()
		return m, cmd, true

	case frameErrMsg:
		g.pending = frame{}
		if g.shm {
			g.shm = false // общая память подвела — дальше PNG в потоке
		} else {
			m.err = "graphics: " + msg.err.Error()
			g.state = gfxNone
		}
		m, cmd := m.syncFrame()
		return m, cmd, true
	}
	return m, nil, false
}

// deleteFrame — команда убрать кадр у терминала ("" — кадра нет).
func deleteFrame(f frame) string {
	if f.id == 0 {
		return ""
	}
	return theme.DeleteImage(f.id)
}

// measureCell — размер клетки из ioctl; 0 — спросить терминал.
func (m model) measureCell() (model, tea.Cmd) {
	if cw, ch := theme.CellSize(); cw > 0 && ch > 0 {
		m.gfx.cw, m.gfx.ch = cw, ch
		return m, nil
	}
	if m.gfx.asked {
		return m, nil
	}
	m.gfx.asked = true
	return m, tea.Raw(theme.RequestCellSize)
}

// wantFrame — какой кадр нужен сейчас (без номера); false — никакой:
// графики нет, размер клетки неизвестен или карте нет места.
func (m model) wantFrame() (frame, bool) {
	g := m.gfx
	l := m.layout()
	if g.state != gfxOK || g.cw <= 0 || g.ch <= 0 || l.small || l.mapW <= 0 || l.mapH <= 0 {
		return frame{}, false
	}
	f := frame{cols: l.mapW, rows: min(l.mapH, theme.PlaceholderMax), v: m.view}
	f.key = fmt.Sprint(f.cols, f.rows, g.cw, g.ch, m.st.Gray, m.st.Bg, m.st.Crosshair, f.v, m.tileGen, m.set.HideNames, m.mode, m.cvGen, m.marksFrameKey())
	return f, true
}

// syncFrame — начать рисовать нужный кадр, если на экране не он и
// другой не в пути (дойдёт — проверим снова).
func (m model) syncFrame() (model, tea.Cmd) {
	want, ok := m.wantFrame()
	g := &m.gfx
	if !ok || g.pending.id != 0 || want.key == g.shown.key || g.waiting {
		return m, nil
	}
	// Тащат вершину — мышь шлёт движения чаще кадров: новый кадр не чаще
	// DragFrame, как при перетаскивании карты (каждый кадр — новая
	// картинка, и весь текст карты терминал перечитывает). Раньше —
	// отложить: дойдёт frameTickMsg — нарисуется последнее положение.
	if now := time.Now(); m.vdrag {
		if wait := DragFrame - now.Sub(g.started); wait > 0 {
			g.waiting = true
			return m, tea.Tick(wait, func(time.Time) tea.Msg { return frameTickMsg{} })
		}
	}
	g.started = time.Now()
	g.next++
	want.id = FirstFrame + g.next
	g.pending = want
	st, cw, ch, shm, src := m.st, g.cw, g.ch, g.shm, m.mapSrc()
	return m, func() tea.Msg { return buildFrame(st, want, cw, ch, shm, src) }
}

// buildFrame рисует кадр f (клетка cw×ch) из тайлов src и готовит его для
// терминала: через общую память (shm) или PNG в потоке.
func buildFrame(st theme.Styles, f frame, cw, ch int, shm bool, src mapSrc) tea.Msg {
	img := mapImage(st, f.v, f.cols, f.rows, cw, ch, src)
	var seq string
	var err error
	if shm {
		seq, err = theme.ImageVirtualShm(f.id, f.cols, f.rows, img)
	} else {
		var b bytes.Buffer
		if err = png.Encode(&b, img); err == nil {
			seq = theme.ImageVirtual(f.id, f.cols, f.rows, b.Bytes())
		}
	}
	if err != nil {
		return frameErrMsg{f, err}
	}
	return tea.Raw(framePayload{f, seq})()
}

// imageRows — место карты из кадра на экране, строки ровно l.mapW:
// заполнители, а где кадра нет (он меньше места, пока рисуется новый), —
// пробелы. Ширина известна заранее — строки не мерятся. Пока кадр и
// место те же, строки берутся готовыми (rowCache).
func (m model) imageRows(l layout) []string {
	f := m.gfx.shown
	key := fmt.Sprint(f.id, f.cols, f.rows, l.mapW, l.mapH)
	if m.rows != nil && m.rows.key == key {
		return m.rows.rows
	}
	n := min(f.cols, l.mapW)
	if f.id == 0 {
		n = 0
	}
	blank := strings.Repeat(" ", l.mapW)
	rest := strings.Repeat(" ", l.mapW-n)
	rows := make([]string, l.mapH)
	for r := range rows {
		rows[r] = blank
		if r < f.rows && n > 0 {
			rows[r] = theme.PlaceholderCells(f.id, r, 0, n) + rest
		}
	}
	if m.rows != nil {
		m.rows.key, m.rows.rows = key, rows
	}
	return rows
}

// rowCache — готовые строки заполнителей последнего кадра. Общая для
// всех копий модели (Bubble Tea копирует её по значению) — указатель.
type rowCache struct {
	key  string
	rows []string
}

// forget — команды убрать картинки карты из терминала (при выходе).
func (g gfx) forget() string {
	var b strings.Builder
	b.WriteString(deleteFrame(g.shown))
	b.WriteString(deleteFrame(g.pending))
	if g.pending.id != 0 {
		theme.RemoveShm(theme.ShmName(fmt.Sprintf("img%d", g.pending.id)))
	}
	return b.String()
}
