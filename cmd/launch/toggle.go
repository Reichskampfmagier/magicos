package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// win+d (launch --toggle) — мгновенно, без запуска заново:
//   - окна нет — открыть (единственный медленный случай: запускается
//     служба с окном);
//   - окно на этом рабочем столе — спрятать в scratchpad sway (окно живёт
//     дальше, его просто не видно);
//   - окно спрятано — достать: sway ставит его на активный стол, то есть
//     на активный монитор (так win+d открывает меню там, где фокус);
//   - окно на другом столе — перенести сюда.
//
// Показанное окно ставится по центру монитора, где фокус.
//
// Окно — обычное плавающее kitty-окно (правило sway в 50-magicos-terminal.conf),
// его держит скрытым в scratchpad служба magicos-launch. Та же схема, что у
// часов (cmd/clock/toggle.go): окно одно, где оно — спрашивается у sway.

// WindowUnit — единица systemd с окном меню; AppID — имя окна в sway.
const (
	WindowUnit = "magicos-launch.service"
	AppID      = "magicos-launch"
)

// Scratchpad — рабочий стол, где sway держит спрятанные окна.
const Scratchpad = "__i3_scratch"

// Что сделать по win+d.
const (
	toggleOpen  = iota // открыть
	toggleHide         // спрятать
	toggleBring        // перенести на этот стол
	toggleShow         // достать из scratchpad
	toggleFocus        // уже здесь: только дать фокус
)

// decide — что сделать по win+d: по дереву окон sway.
func decide(tree swayNode, hide bool) (what int, id int64, ws string) {
	w, at, ok := find(tree, func(n swayNode) bool { return n.AppID == AppID })
	if !ok {
		return toggleOpen, 0, ""
	}
	here := focusedWorkspace(tree)
	switch {
	case at.Name == Scratchpad:
		return toggleShow, w.ID, here
	case at.Name == here && hide:
		return toggleHide, w.ID, here
	case at.Name == here:
		return toggleFocus, w.ID, here
	}
	return toggleBring, w.ID, here
}

// focusedWorkspace — имя рабочего стола, где сейчас фокус.
func focusedWorkspace(root swayNode) string {
	var walk func(n, cur swayNode) (string, bool)
	walk = func(n, cur swayNode) (string, bool) {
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
	name, _ := walk(root, swayNode{})
	return name
}

// toggle — win+d (hide). Без sway узнать, где окно, нельзя — тогда просто
// открыть (уже открытое systemd второй раз не запустит).
func toggle(hide bool) error {
	start := func() error {
		exec.Command("systemctl", "--user", "reset-failed", WindowUnit).Run() // после неудачных запусков
		return exec.Command("systemctl", "--user", "start", WindowUnit).Run()
	}
	sock := swaySocket()
	if sock == "" {
		return start()
	}
	tree, err := swayTree(sock)
	if err != nil {
		return start()
	}
	what, id, ws := decide(tree, hide)
	switch what {
	case toggleOpen:
		// Новое окно правило sway сразу прячет в scratchpad (так служба
		// держит его скрытым с начала сеанса): дождаться и показать.
		if err := start(); err != nil {
			return err
		}
		if id, ok := waitWindow(sock); ok {
			return swaymsg(sock, showCmd(id))
		}
		return nil
	case toggleHide:
		return swaymsg(sock, fmt.Sprintf("[con_id=%d] move scratchpad", id))
	case toggleShow:
		return swaymsg(sock, showCmd(id))
	case toggleFocus:
		return swaymsg(sock, fmt.Sprintf("[con_id=%d] focus", id))
	}
	return swaymsg(sock, fmt.Sprintf("[con_id=%d] move container to workspace %s, focus, move position center", id, quote(ws)))
}

// showCmd — достать окно из scratchpad: sway ставит его на рабочий стол
// в фокусе, то есть на активный монитор, — и по центру этого монитора.
func showCmd(id int64) string {
	return fmt.Sprintf("[con_id=%d] scratchpad show, move position center", id)
}

// waitWindow ждёт, пока окно меню появится в sway (запуск kitty — доли
// секунды), но не дольше 3 секунд.
func waitWindow(sock string) (int64, bool) {
	for range 60 {
		if tree, err := swayTree(sock); err == nil {
			if w, _, ok := find(tree, func(n swayNode) bool { return n.AppID == AppID }); ok {
				return w.ID, true
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	return 0, false
}

// quote — имя рабочего стола в кавычках для команды sway.
func quote(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
}

// swaymsg — команда sway.
func swaymsg(sock, cmd string) error { return exec.Command("swaymsg", "-s", sock, cmd).Run() }

// swayTree — дерево окон sway.
func swayTree(sock string) (swayNode, error) {
	var tree swayNode
	out, err := exec.Command("swaymsg", "-s", sock, "-t", "get_tree", "-r").Output()
	if err == nil {
		err = json.Unmarshal(out, &tree)
	}
	return tree, err
}

// swayNode — узел дерева окон sway (swaymsg -t get_tree), только нужное.
type swayNode struct {
	ID       int64      `json:"id"`
	Type     string     `json:"type"`
	Name     string     `json:"name"`
	AppID    string     `json:"app_id"`
	PID      int        `json:"pid"`
	Focused  bool       `json:"focused"`
	Rect     swayRect   `json:"rect"`
	Window   swayRect   `json:"window_rect"` // сама программа, без рамок окна
	Nodes    []swayNode `json:"nodes"`
	Floating []swayNode `json:"floating_nodes"`
}

type swayRect struct {
	X      int `json:"x"`
	Y      int `json:"y"`
	Width  int `json:"width"`
	Height int `json:"height"`
}

// found — найденное окно: плавающее ли оно.
type found struct {
	swayNode
	floating bool
}

// find ищет окно, для которого match верно, и его рабочий стол.
func find(root swayNode, match func(swayNode) bool) (w found, ws swayNode, ok bool) {
	var walk func(n, cur swayNode, floating bool) bool
	walk = func(n, cur swayNode, floating bool) bool {
		if n.Type == "workspace" {
			cur = n
		}
		if n.Type == "con" || n.Type == "floating_con" {
			if match(n) {
				w, ws, ok = found{n, floating}, cur, true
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
	walk(root, swayNode{}, false)
	return
}

// swaySocket — сокет sway. Окно запускает systemd, а не sway, поэтому
// SWAYSOCK может и не быть: тогда сокет ищется там, где sway его создаёт
// ($XDG_RUNTIME_DIR/sway-ipc.<uid>.<pid>.sock), у живого sway.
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
