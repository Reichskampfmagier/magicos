package main

// window.go — оконная форма superfetch (--window): своё плавающее окно
// kitty (его открывает superfetch --open, openWindow; в отличие от volume и
// wifi окон может быть несколько, sway ставит их в центр), тело —
// то же, что в строчной форме, в рамке theme.Panel:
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
// volume), подсказки — в нижней; черты между блоками сводки доходят до
// правой рамки и стыкуются с ней. Тело стоит по центру окна; место —
// общее для обеих вкладок: столбик при переключении не прыгает. Окно,
// собрав данные, само просит sway подогнать свой размер под тело (как
// clock): без пустот по краям (решение автора 2026-12-10).

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	tea "charm.land/bubbletea/v2"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"magicos/internal/theme"
)

// Стартовый размер окна в знаках: с ним openWindow открывает kitty
// (TestWindowFits); дальше окно само подгоняет его под сводку (fitWindow).
const (
	WindowCols = 124 // как у окон volume и wifi
	WindowRows = 24
)

// AppID — app_id окна в sway (kitty --class): по нему sway ставит окно.
const AppID = "magicos-superfetch"

// windowPad — отступ тела от рамки по бокам, в знаках: один — без
// пустот у рамки (решение автора 2026-12-10).
const windowPad = 1

// windowSize — размер окна в знаках: пока терминал не сообщил — стартовый
// (WindowCols×WindowRows).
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
	return w - 2 - 2*windowPad, h - 2 // рамка и отступы по бокам; сверху и снизу — только рамка
}

// windowView — окно целиком: рамка, вкладки в верхней линии, подсказки
// в нижней, тело по центру.
func (m model) windowView() string {
	st := m.st
	w, h := m.windowSize()
	iw, ih := w-2, max(h-2, 0)
	aw, _ := m.area()

	// Место тела — общее для обеих вкладок (bodySize): столбик при
	// переключении не прыгает, миниатюра — посередине этого места.
	bw, bh := m.bodySize()
	m.span = bh
	body := m.bodyLines(aw)
	padX := max((iw-bw)/2, windowPad)
	padY := max((ih-bh)/2, 0) // без воздуха сверху и снизу (решение автора 2026-12-10)

	// Черты между блоками сводки доходят до правой рамки и стыкуются с
	// ней (┤, решение автора): справа нет обрыва в пустоте.
	rule := strings.Repeat("─", m.ruleWidth())
	rows := make([]string, ih)
	for i, l := range body {
		if r := padY + i; r < ih {
			row := strings.Repeat(" ", padX) + l
			if rw := m.ruleWidth(); rw > 0 && strings.HasSuffix(ansi.Strip(l), rule) {
				row += st.FrameLine(iw - lipgloss.Width(row))
			}
			rows[r] = row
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

// openArgv — команда окна: kitty с app_id AppID и стартовым размером, в
// нём self --window. Свой app_id — чтобы sway ставил окно в центр, а
// лаунчер узнавал его среди других окон kitty.
func openArgv(kitty, self string) []string {
	return []string{kitty, "--class", AppID,
		"-o", "remember_window_size=no",
		"-o", fmt.Sprintf("initial_window_width=%dc", WindowCols),
		"-o", fmt.Sprintf("initial_window_height=%dc", WindowRows),
		self, "--window"}
}

// openWindow — новое окно superfetch: процесс заменяет себя на kitty
// (exec), поэтому окно живёт в том же юните systemd, в котором лаунчер
// запустил superfetch --open. Возвращается только с ошибкой.
func openWindow() error {
	kitty, err := exec.LookPath("kitty")
	if err != nil {
		return fmt.Errorf("no kitty")
	}
	self, err := os.Executable()
	if err != nil {
		return err
	}
	return syscall.Exec(kitty, openArgv(kitty, self), os.Environ())
}

// bodySize — место тела в знаках: самая широкая строка и самая высокая
// вкладка из двух.
func (m model) bodySize() (w, h int) {
	for tab := 0; tab < 2; tab++ {
		m.tab = tab
		body := m.bodyLines(0)
		h = max(h, len(body))
		for _, l := range body {
			w = max(w, lipgloss.Width(l))
		}
	}
	return w, h
}

// fitSize — размер окна под тело: рамка и отступы windowPad по бокам,
// сверху и снизу — только рамка. Не уже подсказок и вкладок.
func (m model) fitSize() (cols, rows int) {
	bw, bh := m.bodySize()
	minW := lipgloss.Width(theme.HintLine(m.hints())) + 6
	return max(bw+2*windowPad, minW) + 2, bh + 2
}

// fitWindow — команда: окно — по размеру тела (fitSize), и снова в центр.
// Размер знака — точный, дробный, как в clock: область программы в окне
// (без рамок sway), делённая на нынешнее число знаков. Не sway, окна не
// нашлось или оно не плавающее — окно остаётся как есть.
func (m model) fitWindow() tea.Cmd {
	curC, curR := m.width, m.height
	cols, rows := m.fitSize()
	if curC <= 0 || curR <= 0 || (curC == cols && curR == rows) {
		return nil
	}
	return func() tea.Msg {
		sock := swaySocket()
		if sock == "" {
			return nil
		}
		w, ok := ownWindow(sock, os.Getppid()) // окно — терминал, сводка работает в нём
		if !ok || w.Window.Width <= 0 || w.Window.Height <= 0 {
			return nil
		}
		cw := float64(w.Window.Width) / float64(curC)
		ch := float64(w.Window.Height) / float64(curR)
		decoW, decoH := w.Rect.Width-w.Window.Width, w.Rect.Height-w.Window.Height // рамки sway
		width := int(math.Round(float64(cols)*cw)) + max(decoW, 0)
		height := int(math.Round(float64(rows)*ch)) + max(decoH, 0)
		exec.Command("swaymsg", "-s", sock, fmt.Sprintf("[con_id=%d] resize set width %d px height %d px, move position center", w.ID, width, height)).Run()
		return nil
	}
}

// swayNode — узел дерева окон sway (swaymsg -t get_tree), только нужное.
type swayNode struct {
	ID       int64      `json:"id"`
	Type     string     `json:"type"`
	PID      int        `json:"pid"`
	Rect     swayRect   `json:"rect"`
	Window   swayRect   `json:"window_rect"` // сама программа, без рамок окна
	Nodes    []swayNode `json:"nodes"`
	Floating []swayNode `json:"floating_nodes"`
}

type swayRect struct {
	Width  int `json:"width"`
	Height int `json:"height"`
}

// ownWindow — плавающее окно процесса pid в дереве sway.
func ownWindow(sock string, pid int) (swayNode, bool) {
	out, err := exec.Command("swaymsg", "-s", sock, "-t", "get_tree", "-r").Output()
	var tree swayNode
	if err != nil || json.Unmarshal(out, &tree) != nil || pid <= 0 {
		return swayNode{}, false
	}
	var walk func(n swayNode, floating bool) (swayNode, bool)
	walk = func(n swayNode, floating bool) (swayNode, bool) {
		if floating && n.PID == pid && (n.Type == "con" || n.Type == "floating_con") {
			return n, true
		}
		for _, c := range n.Nodes {
			if w, ok := walk(c, floating); ok {
				return w, true
			}
		}
		for _, c := range n.Floating {
			if w, ok := walk(c, true); ok {
				return w, true
			}
		}
		return swayNode{}, false
	}
	return walk(tree, false)
}

// swaySocket — сокет sway: SWAYSOCK, а без него — живой sway-ipc.<uid>.*
// в XDG_RUNTIME_DIR (как в clock). Нет — "".
func swaySocket() string {
	if s := os.Getenv("SWAYSOCK"); s != "" {
		return s
	}
	dir := os.Getenv("XDG_RUNTIME_DIR")
	if !filepath.IsAbs(dir) {
		return ""
	}
	l, _ := filepath.Glob(filepath.Join(dir, fmt.Sprintf("sway-ipc.%d.*.sock", os.Getuid())))
	for _, s := range l {
		parts := strings.Split(filepath.Base(s), ".")
		if len(parts) != 4 {
			continue
		}
		if pid, err := strconv.Atoi(parts[2]); err == nil {
			if _, err := os.Stat(fmt.Sprintf("/proc/%d", pid)); err == nil {
				return s
			}
		}
	}
	return ""
}
