package main

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"golang.org/x/image/vector"

	"magicos/internal/theme"
)

// Секция socket — пока заглушка: настоящего сокета ещё нет, состояние
// задаётся только для проверки вида (MAGICOS_MAP_SOCKET, см. ниже). Две
// строки: состояние и скорость; справа разъём картинкой kitty на обе
// строки блока, цветом состояния. Разъём — из макета, но отзеркаленный:
// верхняя половина (контакты, огоньки по углам) повторена внизу вместо
// защёлки, рисунок симметричен сверху и снизу.
//
//	none        ○ серый           сокета нет (по умолчанию)
//	off         × красный ровно   выключен пользователем
//	waiting     ◉ оранжевый ровно включён, клиента нет
//	connecting  ◌ оранжевый, мигает   подключается
//	idle        ● зелёный         подключён, передачи нет (0 B/s)
//	transfer    ● зелёный         подключён, идёт передача
//	error       ! коралловый      ошибка (refused)
//
// У подключённого огоньки разъёма горят и гнездо подсвечено.

// SocketID — номер картинки разъёма (цвет её заполнителей).
const SocketID = 0x4D0E06

// Рисунок — в единицах макета (viewBox 60×60), середина — y = 30.
const (
	sockSize = 60.0
	sockMid  = 30.0
	sockLine = 1.6
	sockPin  = 1.2  // контакты
	sockLed  = 1.0  // огоньки
	SockGlow = 0.22 // подсветка гнезда у подключённого (как в макете)
)

// sockBounds — видимые края рисунка (корпус с полтолщины линии), от них
// поля картинки (picBox).
var sockBounds = [4]float64{4 - sockLine/2, 5 - sockLine/2, 56 + sockLine/2, 55 + sockLine/2}

// socketCols — сколько знаков займёт разъём; 0 — клетка неизвестна.
func socketCols(cw, ch int) int {
	cols, _, _, _, _ := picBox(cw, ch, aspect(sockBounds))
	return cols
}

// sockKind — состояние сокета.
type sockKind int

const (
	sockNone sockKind = iota
	sockOff
	sockWaiting
	sockConnecting
	sockIdle
	sockTransfer
	sockError
	nSockKinds
)

// sockNames — имена состояний: подпись в секции и значение
// MAGICOS_MAP_SOCKET.
var sockNames = [nSockKinds]string{"none", "off", "waiting", "connecting", "idle", "transfer", "error"}

// sockState — что показывает секция socket.
type sockState struct {
	kind sockKind
	rate float64 // байт в секунду, у transfer
	err  string  // у error: причина коротко
}

// SockEnv — переменная окружения, которой задаётся состояние заглушки
// для проверки вида: MAGICOS_MAP_SOCKET=transfer bin/map.
const SockEnv = "MAGICOS_MAP_SOCKET"

// sockFromEnv — состояние заглушки из SockEnv; нет или незнакомое — none.
func sockFromEnv() sockState {
	s := sockState{}
	for k, n := range sockNames {
		if n == os.Getenv(SockEnv) {
			s.kind = sockKind(k)
		}
	}
	switch s.kind {
	case sockTransfer:
		s.rate = 1.24e6 // как в макете
	case sockError:
		s.err = "refused"
	}
	return s
}

// state — цвет состояния (палитра CLAUDE.md).
func (s sockState) state() theme.State {
	switch s.kind {
	case sockOff:
		return theme.Off
	case sockWaiting:
		return theme.Paused
	case sockConnecting:
		return theme.Progress
	case sockIdle, sockTransfer:
		return theme.Active
	case sockError:
		return theme.Error
	}
	return theme.Inactive
}

// connected — подключён: огоньки горят, гнездо подсвечено.
func (s sockState) connected() bool { return s.kind == sockIdle || s.kind == sockTransfer }

// blinks — состояние мигает: нужны кадры мигания.
func (s sockState) blinks() bool { return s.kind == sockConnecting }

// label — подпись состояния.
func (s sockState) label() string {
	if s.connected() {
		return "connected"
	}
	return sockNames[s.kind]
}

// rateText — скорость словами: «1.24 MB/s»; не подключён — прочерк.
func (s sockState) rateText() string {
	if !s.connected() {
		return "—"
	}
	r := s.rate
	for _, u := range []string{"B/s", "KB/s", "MB/s"} {
		if r < 1000 || u == "MB/s" {
			if u == "B/s" {
				return fmt.Sprintf("%.0f %s", r, u)
			}
			return fmt.Sprintf("%.2f %s", r, u)
		}
		r /= 1000
	}
	return ""
}

// socketRows — строки секции socket шириной w. st — уже с миганием
// (Pulse): «подключается» мигает само.
func (m model) socketRows(st theme.Styles, w int) []string {
	label := func(name string) string { return st.Header.Render(pad(name, 7)) }
	s := m.socket
	c := lipgloss.NewStyle().Foreground(st.Color(s.state()))
	state := st.Glyph(s.state()) + c.Render(" "+s.label())
	if s.err != "" {
		state += st.Dim.Render(" " + s.err)
	}
	rate := st.Dim.Render("—")
	if s.connected() {
		rate = st.Row.Render(s.rateText())
	}
	rows := []string{label("state:") + state, label("rate:") + rate}
	return m.sideRows(st, rows, w, secSocket, SocketID)
}

// sockColor — цвет разъёма сейчас: цвет состояния; «подключается» в
// погашенной фазе — тусклый серый, как текст.
func (m model) sockColor() color.Color {
	st := m.st
	switch k := m.socket.state(); {
	case k == theme.Inactive:
		return st.Gray[0]
	case k == theme.Progress && !theme.ProgressOn(m.now):
		return st.Gray[0]
	default:
		return st.Color(k)
	}
}

// mirror — отрезки верхней половины и их отражение вниз: (x, y) →
// (x, 60 − y).
func mirror(segs [][4]float64) [][4]float64 {
	out := append([][4]float64{}, segs...)
	for _, s := range segs {
		out = append(out, [4]float64{s[0], sockSize - s[1], s[2], sockSize - s[3]})
	}
	return out
}

// sockRect — рамка прямоугольника отрезками.
func sockRect(x, y, w, h float64) [][4]float64 {
	return [][4]float64{{x, y, x + w, y}, {x + w, y, x + w, y + h}, {x + w, y + h, x, y + h}, {x, y + h, x, y}}
}

// socketImage — картинка разъёма цвета c: cols знаков × TopH строк, у
// правого края (picBox). lit — подключён: огоньки залиты, гнездо
// подсвечено цветом c на доле SockGlow поверх фона bg.
func socketImage(c, bg color.Color, lit bool, cw, ch int) *image.NRGBA {
	b := sockBounds
	cols, ox, oy, _, ph := picBox(cw, ch, aspect(b))
	w, h := cols*cw, TopH*ch
	k := ph / (b[3] - b[1])
	pt := func(x, y float64) (float32, float32) { return float32(ox + (x-b[0])*k), float32(oy + (y-b[1])*k) }
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	box := func(x0, y0, x1, y1 float64, col color.Color) { // залитый прямоугольник
		ax, ay := pt(x0, y0)
		bx, by := pt(x1, y1)
		f := vector.NewRasterizer(w, h)
		f.MoveTo(ax, ay)
		f.LineTo(bx, ay)
		f.LineTo(bx, by)
		f.LineTo(ax, by)
		f.ClosePath()
		f.Draw(img, img.Bounds(), image.NewUniform(col), image.Point{})
	}
	if lit {
		// Подсветка гнезда — в макете от 23 до середины, отзеркалено.
		box(15, 23, 45, sockSize-23, theme.Mix(bg, c, SockGlow))
		for _, x := range []float64{7, 46} {
			box(x, 8, x+7, 11, c)
			box(x, sockSize-11, x+7, sockSize-8, c)
		}
	}
	r := vector.NewRasterizer(w, h)
	stroke := func(segs [][4]float64, lw float64) {
		for _, s := range segs {
			strokeSeg(r, pt, s, float32(max(lw*k, 1)))
		}
	}

	// Корпус симметричен сам: рамка 4…56 × 5…55.
	stroke(sockRect(4, 5, 52, 50), sockLine)
	// Верхняя половина гнезда: верх и бока до середины — и то же внизу.
	stroke(mirror([][4]float64{{11, 14, 49, 14}, {11, 14, 11, sockMid}, {49, 14, 49, sockMid}}), sockLine)
	// Контакты сверху — и снизу.
	var pins [][4]float64
	for i := range 8 {
		x := 17 + 3.7*float64(i)
		pins = append(pins, [4]float64{x, 14, x, 21})
	}
	stroke(mirror(pins), sockPin)
	// Огоньки по углам — и внизу.
	var leds [][4]float64
	for _, x := range []float64{7, 46} {
		leds = append(leds, sockRect(x, 8, 7, 3)...)
	}
	stroke(mirror(leds), sockLed)

	r.Draw(img, img.Bounds(), image.NewUniform(c), image.Point{})
	return img
}

// socketSent — какая картинка разъёма уже в терминале. Общая для копий
// модели — указатель.
type socketSent struct{ key string }

// syncSocket — разъём изменился: отдать терминалу новую картинку
// (заполнители в тексте уже на месте).
func (m model) syncSocket() tea.Cmd {
	cw, ch := m.gfx.cw, m.gfx.ch
	if m.sock == nil || m.gfx.state != gfxOK || socketCols(cw, ch) == 0 {
		return nil
	}
	c, lit := m.sockColor(), m.socket.connected()
	key := fmt.Sprint(cw, ch, c, lit, m.st.Bg)
	if key == m.sock.key {
		return nil
	}
	var b bytes.Buffer
	if png.Encode(&b, socketImage(c, m.st.Bg, lit, cw, ch)) != nil {
		return nil
	}
	m.sock.key = key
	return tea.Raw(theme.ImageVirtual(SocketID, socketCols(cw, ch), TopH, b.Bytes()))
}
