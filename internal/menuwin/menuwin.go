// Package menuwin — окно-меню MagicOS, которое живёт весь сеанс скрытым:
// обычное плавающее kitty-окно, его держит в scratchpad sway служба
// systemd, а клавиша (win+d — launch, win+v — clip) показывает и прячет
// его через sway мгновенно, без запуска заново. Окно одно; где оно —
// спрашивается у sway.
package menuwin

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
)

// Scratchpad — рабочий стол, где sway держит спрятанные окна.
const Scratchpad = "__i3_scratch"

// Window — окно-меню: служба systemd, которая его держит, и его app_id в sway.
type Window struct {
	Unit  string // например magicos-launch.service
	AppID string // например magicos-launch
}

// Что сделать по клавише меню.
const (
	ToggleOpen  = iota // открыть
	ToggleHide         // спрятать
	ToggleBring        // перенести на этот стол
	ToggleShow         // достать из scratchpad
	ToggleFocus        // уже здесь: только дать фокус
)

// Decide — что сделать по клавише меню: по дереву окон sway.
//   - окна нет — открыть (единственный медленный случай: запускается
//     служба с окном);
//   - окно на этом рабочем столе — спрятать в scratchpad (окно живёт
//     дальше, его просто не видно); hide == false — только дать фокус;
//   - окно спрятано — достать: sway ставит его на активный стол, то есть
//     на активный монитор (так меню открывается там, где фокус);
//   - окно на другом столе — перенести сюда.
func (w Window) Decide(tree Node, hide bool) (what int, id int64, ws string) {
	n, at, ok := Find(tree, func(n Node) bool { return n.AppID == w.AppID })
	if !ok {
		return ToggleOpen, 0, ""
	}
	here := FocusedWorkspace(tree)
	switch {
	case at.Name == Scratchpad:
		return ToggleShow, n.ID, here
	case at.Name == here && hide:
		return ToggleHide, n.ID, here
	case at.Name == here:
		return ToggleFocus, n.ID, here
	}
	return ToggleBring, n.ID, here
}

// Toggle — клавиша меню. Показанное окно ставится по центру монитора, где
// фокус. Без sway узнать, где окно, нельзя — тогда просто открыть (уже
// открытое systemd второй раз не запустит).
func (w Window) Toggle(hide bool) error {
	start := func() error {
		exec.Command("systemctl", "--user", "reset-failed", w.Unit).Run() // после неудачных запусков
		return exec.Command("systemctl", "--user", "start", w.Unit).Run()
	}
	sock := Socket()
	if sock == "" {
		return start()
	}
	tree, err := Tree(sock)
	if err != nil {
		return start()
	}
	what, id, ws := w.Decide(tree, hide)
	switch what {
	case ToggleOpen:
		// Новое окно правило sway сразу прячет в scratchpad (так служба
		// держит его скрытым с начала сеанса): дождаться и показать.
		if err := start(); err != nil {
			return err
		}
		if id, ok := w.wait(sock); ok {
			return Msg(sock, showCmd(id))
		}
		return nil
	case ToggleHide:
		return Msg(sock, fmt.Sprintf("[con_id=%d] move scratchpad", id))
	case ToggleShow:
		return Msg(sock, showCmd(id))
	case ToggleFocus:
		return Msg(sock, fmt.Sprintf("[con_id=%d] focus", id))
	}
	return Msg(sock, fmt.Sprintf("[con_id=%d] move container to workspace %s, focus, move position center", id, Quote(ws)))
}

// showCmd — достать окно из scratchpad: sway ставит его на рабочий стол
// в фокусе, то есть на активный монитор, — и по центру этого монитора.
func showCmd(id int64) string {
	return fmt.Sprintf("[con_id=%d] scratchpad show, move position center", id)
}

// wait ждёт, пока окно меню появится в sway (запуск kitty — доли
// секунды), но не дольше 3 секунд.
func (w Window) wait(sock string) (int64, bool) {
	for range 60 {
		if tree, err := Tree(sock); err == nil {
			if n, _, ok := Find(tree, func(n Node) bool { return n.AppID == w.AppID }); ok {
				return n.ID, true
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	return 0, false
}

// HideMsg — окно меню спрятано (или не спряталось: Err).
type HideMsg struct{ Err error }

// Hide прячет окно меню, в котором работает программа: sway уносит его
// в scratchpad. Программа запущена не в своём окне (в обычном терминале) —
// она просто выходит.
func (w Window) Hide() tea.Cmd {
	if os.Getenv("KITTY_WINDOW_ID") == "" {
		return tea.Quit
	}
	return func() tea.Msg {
		own, err := w.hideOwn()
		if err == nil && !own {
			return tea.Quit()
		}
		return HideMsg{err}
	}
}

// hideOwn уносит в scratchpad окно меню, если программа работает в нём:
// окно с app_id меню, чей PID (kitty) — родительский для программы.
// own — окно своё; нет — значит, программа запущена в обычном терминале,
// и его окно прятать нельзя.
func (w Window) hideOwn() (own bool, err error) {
	sock := Socket()
	if sock == "" {
		return false, nil
	}
	tree, err := Tree(sock)
	if err != nil {
		return false, err
	}
	pid := os.Getppid()
	n, _, ok := Find(tree, func(n Node) bool { return n.AppID == w.AppID && n.PID == pid })
	if !ok {
		return false, nil
	}
	return true, Msg(sock, fmt.Sprintf("[con_id=%d] move scratchpad", n.ID))
}

// FocusedWorkspace — имя рабочего стола, где сейчас фокус.
func FocusedWorkspace(root Node) string {
	var walk func(n, cur Node) (string, bool)
	walk = func(n, cur Node) (string, bool) {
		if n.Type == "workspace" {
			cur = n
		}
		if n.Focused {
			return cur.Name, true
		}
		for _, c := range append(n.Nodes, n.Floating...) {
			if name, ok := walk(c, cur); ok {
				return name, true
			}
		}
		return "", false
	}
	name, _ := walk(root, Node{})
	return name
}

// Quote — имя рабочего стола в кавычках для команды sway.
func Quote(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
}

// Msg — команда sway.
func Msg(sock, cmd string) error { return exec.Command("swaymsg", "-s", sock, cmd).Run() }

// Tree — дерево окон sway.
func Tree(sock string) (Node, error) {
	var tree Node
	out, err := exec.Command("swaymsg", "-s", sock, "-t", "get_tree", "-r").Output()
	if err == nil {
		err = json.Unmarshal(out, &tree)
	}
	return tree, err
}

// Node — узел дерева окон sway (swaymsg -t get_tree), только нужное.
type Node struct {
	ID       int64  `json:"id"`
	Type     string `json:"type"`
	Name     string `json:"name"`
	AppID    string `json:"app_id"`
	PID      int    `json:"pid"`
	Focused  bool   `json:"focused"`
	Rect     Rect   `json:"rect"`
	Window   Rect   `json:"window_rect"` // сама программа, без рамок окна
	Nodes    []Node `json:"nodes"`
	Floating []Node `json:"floating_nodes"`
}

// Rect — прямоугольник в пикселях.
type Rect struct {
	X      int `json:"x"`
	Y      int `json:"y"`
	Width  int `json:"width"`
	Height int `json:"height"`
}

// Found — найденное окно: плавающее ли оно.
type Found struct {
	Node
	Floating bool
}

// Find ищет окно, для которого match верно, и его рабочий стол.
func Find(root Node, match func(Node) bool) (w Found, ws Node, ok bool) {
	var walk func(n, cur Node, floating bool) bool
	walk = func(n, cur Node, floating bool) bool {
		if n.Type == "workspace" {
			cur = n
		}
		if n.Type == "con" || n.Type == "floating_con" {
			if match(n) {
				w, ws, ok = Found{n, floating}, cur, true
				return true
			}
		}
		for _, c := range n.Nodes {
			if walk(c, cur, floating) {
				return true
			}
		}
		for _, c := range n.Floating {
			if walk(c, cur, true) {
				return true
			}
		}
		return false
	}
	walk(root, Node{}, false)
	return
}

// Socket — сокет sway. Окно запускает systemd, а не sway, поэтому
// SWAYSOCK может и не быть: тогда сокет ищется там, где sway его создаёт
// ($XDG_RUNTIME_DIR/sway-ipc.<uid>.<pid>.sock), у живого sway.
func Socket() string {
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
