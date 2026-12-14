package theme

import (
	"bytes"
	"fmt"
	"os"
	"strings"

	"golang.org/x/sys/unix"
)

// BottomGap — пустые строки под окном строчной утилиты (mnt, wifi,
// powermenu): окно открывается не у самого низа терминала, а чуть выше.
const BottomGap = 10

// gapEnd — последняя строка отступа: пробел, тусклый (невидимый).
// Bubble Tea v2 не печатает пустые строки в конце кадра, поэтому терминал
// у нижнего края не прокручивался бы и отступа не было бы. Пробел с
// атрибутом для него не пустая клетка: он его печатает, и терминал
// прокручивается на весь отступ.
const gapEnd = "\x1b[2m \x1b[22m"

// Gap — отступ под окном строчной утилиты: дописывается в конец кадра.
func Gap() string { return strings.Repeat("\n", BottomGap) + gapEnd }

// InlineFrame — где на экране терминала стоит окно строчной утилиты: мышь
// сообщает строку экрана, а утилите нужна строка своего окна. Окно
// начинается там, где стоял курсор при запуске (CursorRow); когда кадр
// дорастает до низа терминала, терминал прокручивается и окно уезжает
// вверх. Кадр, что выше терминала, Bubble Tea обрезает — он стоит с
// первой строки. Нулевое значение — место неизвестно: мышь не работает.
type InlineFrame struct {
	top, screenH int
	known        bool
}

// NewInlineFrame — окно, которое начнётся на строке top экрана высотой
// screenH (обе — из CursorRow).
func NewInlineFrame(top, screenH int) *InlineFrame {
	return &InlineFrame{top: top, screenH: screenH, known: screenH > 0}
}

// Drawn — кадр из lines строк нарисован: если он не влез, окно поднялось.
func (f *InlineFrame) Drawn(lines int) {
	if f == nil || !f.known {
		return
	}
	f.top = max(min(f.top, f.screenH-lines), 0)
}

// Resize — у терминала новая высота.
func (f *InlineFrame) Resize(screenH int) {
	if f == nil || !f.known || screenH <= 0 {
		return
	}
	f.screenH = screenH
	f.top = min(f.top, screenH-1)
}

// Row — строка окна (с нуля) под строкой экрана y; false — место окна
// неизвестно или y выше окна.
func (f *InlineFrame) Row(y int) (int, bool) {
	if f == nil || !f.known || y < f.top {
		return 0, false
	}
	return y - f.top, true
}

// FrameLines — сколько строк в кадре.
func FrameLines(frame string) int { return strings.Count(frame, "\n") + 1 }

// CursorRow — на какой строке экрана (с нуля) стоит курсор и какой высоты
// терминал. Спрашивает сам терминал (CSI 6n) через /dev/tty, поэтому
// вызывается до запуска Bubble Tea: потом ответ достался бы ему. false —
// терминал не ответил за четверть секунды.
func CursorRow() (row, screenH int, ok bool) {
	tty, err := os.OpenFile("/dev/tty", os.O_RDWR, 0)
	if err != nil {
		return 0, 0, false
	}
	defer tty.Close()
	fd := int(tty.Fd())
	ws, err := unix.IoctlGetWinsize(fd, unix.TIOCGWINSZ)
	if err != nil || ws.Row == 0 {
		return 0, 0, false
	}
	old, err := unix.IoctlGetTermios(fd, unix.TCGETS)
	if err != nil {
		return 0, 0, false
	}
	raw := *old
	raw.Lflag &^= unix.ICANON | unix.ECHO
	raw.Cc[unix.VMIN], raw.Cc[unix.VTIME] = 0, 3 // ждать байт до 0,3 с
	if err := unix.IoctlSetTermios(fd, unix.TCSETS, &raw); err != nil {
		return 0, 0, false
	}
	defer unix.IoctlSetTermios(fd, unix.TCSETS, old)
	if _, err := tty.WriteString("\x1b[6n"); err != nil {
		return 0, 0, false
	}
	// Ответ — ESC [ строка ; столбец R.
	var reply []byte
	buf := make([]byte, 32)
	for len(reply) < 64 {
		n, err := tty.Read(buf)
		if n == 0 || err != nil {
			return 0, 0, false
		}
		reply = append(reply, buf[:n]...)
		if i := bytes.IndexByte(reply, 'R'); i >= 0 {
			reply = reply[:i]
			break
		}
	}
	j := bytes.LastIndex(reply, []byte("\x1b["))
	if j < 0 {
		return 0, 0, false
	}
	var r, c int
	if _, err := fmt.Sscanf(string(reply[j+2:]), "%d;%d", &r, &c); err != nil || r < 1 {
		return 0, 0, false
	}
	return r - 1, int(ws.Row), true
}
