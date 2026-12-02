package main

import (
	"fmt"
	"math"
	"os"

	tea "charm.land/bubbletea/v2"

	"magicos/internal/theme"
)

// Компактный режим: D на экране времени. Остаётся только клетка «local
// time and date», без вкладок; окно само сжимается под неё. Из него одно
// действие — D, назад в полный вид (и Q — закрыть окно). Когда что-то срабатывает, компактный
// режим выключается, окно возвращает свой размер и открывает вкладку, где
// сработало. В настройках — открывать ли окно сразу в компактном режиме.

// Размер окна в знаках: компактный и полный (полный — как в
// magicos-clock.service).
const (
	CompactCols, CompactRows = 40, 11 // клетка впритык: без пустых строк сверху и снизу
	FullCols, FullRows       = 80, 20
)

// enterCompact — в компактный режим: окно сжимается.
func (m model) enterCompact() (model, tea.Cmd) {
	m.compact = true
	m.help = false
	mm, paint := m.repaint()
	return mm, tea.Batch(paint, m.resizeWindow(CompactCols, CompactRows))
}

// leaveCompact — в полный вид: окно возвращает размер.
func (m model) leaveCompact() (model, tea.Cmd) {
	m.compact = false
	mm, paint := m.repaint()
	return mm, tea.Batch(paint, m.resizeWindow(FullCols, FullRows))
}

// compactView — кадр компактного режима: рамка без вкладок, внутри время
// и дата, внизу «d full · q quit».
func (m model) compactView(st theme.Styles) (string, []bigText) {
	iw, ih := max(m.width-2, 1), max(m.height-2, 1)
	rows, big := m.timeCell(st, iw, ih, 0)
	hint := " " + st.Hint.Render(theme.HintLine([]theme.KeyHint{{Key: "d", Do: "full"}, {Key: "q", Do: "quit"}})) + " "
	return st.Panel(m.width, st.FrameLine(iw), rows, st.FrameLabel(iw, hint)), big
}

// resizeWindow — команда: окно часов — cols×rows знаков, и снова на своё
// место (place.go). Размер знака — точный, дробный: сама область программы
// в окне (без рамок sway), делённая на нынешнее число знаков. Округлённый
// размер из терминала не годится: окно выходило бы на несколько пикселей
// больше, и терминал оставлял бы их пустой полосой у края. Не sway или
// окно не плавающее — ничего.
func (m model) resizeWindow(cols, rows int) tea.Cmd {
	curC, curR := m.width, m.height
	if curC <= 0 || curR <= 0 || (curC == cols && curR == rows) {
		return nil
	}
	return func() tea.Msg {
		sock := swaySocket()
		if sock == "" {
			return nil
		}
		pid := os.Getppid()
		tree, err := swayTree(sock)
		if err != nil {
			return nil
		}
		w, ws, ok := find(tree, func(n swayNode) bool { return pid > 0 && n.PID == pid })
		if !ok || !w.floating {
			return nil
		}
		if w.Window.Width <= 0 || w.Window.Height <= 0 {
			return nil
		}
		cw := float64(w.Window.Width) / float64(curC)
		ch := float64(w.Window.Height) / float64(curR)
		decoW, decoH := w.Rect.Width-w.Window.Width, w.Rect.Height-w.Window.Height // рамки sway
		w.Rect.Width = int(math.Round(float64(cols)*cw)) + max(decoW, 0)
		w.Rect.Height = int(math.Round(float64(rows)*ch)) + max(decoH, 0)
		swaymsg(sock, fmt.Sprintf("[con_id=%d] resize set width %d px height %d px", w.ID, w.Rect.Width, w.Rect.Height))
		moveTo(sock, w, ws)
		return nil
	}
}
