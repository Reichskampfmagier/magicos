package main

// window.go — оконная форма superfetch (--window), как у volume и wifi:
// своё плавающее окно kitty (служба magicos-superfetch, sway ставит его в
// центр), тело — то же, что в строчной форме, в рамке theme.Panel:
//
//	┌─ ¹system ─ ²hardware ────────────────────────────────────────┐
//	│                                                              │
//	│        ░░░░░░░░    user@host                                 │
//	│        ░серафим    ───────────────                           │
//	│        ░░░░░░░░    kernel: …          shell: …               │
//	│                    …                                         │
//	│                                                              │
//	└──────────────────── ←→ tabs · q quit ────────────────────────┘
//
// Вкладки — в верхней линии рамки (цифра — надстрочным знаком, как в
// volume), подсказки — в нижней. Тело стоит по центру окна; место
// считается по вкладке system, и вкладка hardware встаёт в ту же точку:
// столбик при переключении не прыгает.

import (
	"os/exec"
	"strings"

	"charm.land/lipgloss/v2"

	"magicos/internal/theme"
)

// Размер окна в знаках: его задаёт служба magicos-superfetch
// (TestWindowFits, TestWindowUnitSize).
const (
	WindowCols = 124 // как у окон volume и wifi
	WindowRows = 24
)

// WindowUnit — служба systemd пользователя с окном: через неё окно одно.
const WindowUnit = "magicos-superfetch.service"

// AppID — app_id окна в sway (kitty --class): по нему sway ставит окно.
const AppID = "magicos-superfetch"

// windowPad — отступ тела от рамки по бокам, в знаках.
const windowPad = 2

// windowSize — размер окна в знаках: пока терминал не сообщил — размер
// из службы.
func (m model) windowSize() (int, int) {
	if m.width <= 0 || m.height <= 0 {
		return WindowCols, WindowRows
	}
	return m.width, m.height
}

// area — место под тело сводки в знаках: в строчной форме — терминал, в
// окне — внутри рамки без отступов по бокам. По нему сжимается миниатюра.
func (m model) area() (int, int) {
	if !m.window {
		return m.width, m.height
	}
	w, h := m.windowSize()
	return w - 2 - 2*windowPad, h - 2
}

// windowView — окно целиком: рамка, вкладки в верхней линии, подсказки
// в нижней, тело по центру.
func (m model) windowView() string {
	st := m.st
	w, h := m.windowSize()
	iw, ih := w-2, max(h-2, 0)
	aw, _ := m.area()
	body := m.bodyLines(aw)

	// Место тела — по вкладке system: серафим, два пробела, блок пар
	// (ruleWidth) в ширину и столько строк, сколько у сводки, в высоту.
	_, sa := m.seraphimLines()
	bw := sa + 2 + m.ruleWidth()
	bh := m.seraphimRows()
	padX := max((iw-bw)/2, windowPad)
	padY := max((ih-bh)/2, 1) // сверху хотя бы строка воздуха, как в окнах volume и wifi

	rows := make([]string, ih)
	for i, l := range body {
		if r := padY + i; r < ih {
			rows[r] = strings.Repeat(" ", padX) + l
		}
	}

	tabs := st.Tabs([]theme.Tab{
		{Key: theme.Superscript(1), Name: "system"},
		{Key: theme.Superscript(2), Name: "hardware"},
	}, m.tab, iw)
	label := ""
	if hint := theme.HintLine(m.hints()); lipgloss.Width(hint)+2 <= iw {
		label = " " + st.Hint.Render(hint) + " "
	}
	return st.Panel(w, tabs, rows, st.FrameLabel(iw, label))
}

// toggle — окно открыто — закрыть (остановить его службу), нет — открыть.
func toggle() error {
	if exec.Command("systemctl", "--user", "is-active", "--quiet", WindowUnit).Run() == nil {
		return exec.Command("systemctl", "--user", "stop", WindowUnit).Run()
	}
	exec.Command("systemctl", "--user", "reset-failed", WindowUnit).Run() // после неудачных запусков
	return exec.Command("systemctl", "--user", "start", WindowUnit).Run()
}
