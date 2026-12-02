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

	tea "charm.land/bubbletea/v2"
)

// Своё место окна часов (clock --place): центр окна — на пересечении линий,
// делящих рабочий стол на трети: ⅔ ширины слева и ⅓ высоты сверху. Так окно
// всегда появляется в одной и той же точке, на любом экране. Сам sway так
// ставить не умеет (только за левый верхний угол), поэтому окно, уже
// появившись, само просит его передвинуть: swaymsg, как и остальное, —
// тонкий слой над тем, что есть в системе.

// PlaceTries, PlaceEvery — сколько раз и как часто искать своё окно: оно
// может появиться на экране чуть позже, чем запустилась программа в нём.
const (
	PlaceTries = 20
	PlaceEvery = 50 * time.Millisecond
)

// placeWindow ставит окно на место. Не вышло (не sway, нет окна) — окно
// просто остаётся там, где его поставил sway.
func placeWindow() tea.Msg {
	sock := swaySocket()
	if sock == "" {
		return nil
	}
	pid := os.Getppid() // окно — это терминал, а часы работают в нём
	for range PlaceTries {
		if tree, err := swayTree(sock); err == nil {
			if w, ws, ok := find(tree, func(n swayNode) bool { return pid > 0 && n.PID == pid }); ok && w.floating {
				moveTo(sock, w, ws)
				return nil
			}
		} else {
			return nil
		}
		time.Sleep(PlaceEvery)
	}
	return nil
}

// moveTo ставит окно w на его место на рабочем столе ws.
func moveTo(sock string, w found, ws swayNode) {
	x, y := spot(w.Rect, ws.Rect)
	swaymsg(sock, fmt.Sprintf("[con_id=%d] move absolute position %d %d", w.ID, x, y))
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

// spot — куда поставить левый верхний угол окна w на столе ws: центр —
// на ⅔ ширины и ⅓ высоты стола, но целиком в пределах стола.
func spot(w, ws swayRect) (x, y int) {
	x = ws.X + min(max(ws.Width*2/3-w.Width/2, 0), max(ws.Width-w.Width, 0))
	y = ws.Y + min(max(ws.Height/3-w.Height/2, 0), max(ws.Height-w.Height, 0))
	return x, y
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
