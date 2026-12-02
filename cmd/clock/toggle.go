package main

import (
	"fmt"
	"os/exec"
	"strings"
)

// win+w (clock --toggle) — мгновенно, без запуска заново:
//   - часов нет — открыть (это единственный медленный случай: запускается
//     терминал);
//   - часы на другом рабочем столе — перенести сюда, на своё место;
//   - часы на этом столе — спрятать в scratchpad sway (окно живёт дальше,
//     его просто не видно);
//   - часы спрятаны — достать сюда, на своё место.
//
// clock --show — то же, но никогда не прячет: так служба clockd зовёт окно,
// когда что-то сработало. Открывает окно systemd (WindowUnit), поэтому оно
// всегда одно; где окно — спрашивается у sway.

// WindowUnit — единица systemd с окном часов; AppID — имя окна в sway.
const (
	WindowUnit = "magicos-clock.service"
	AppID      = "magicos-clock"
)

// Scratchpad — рабочий стол, где sway держит спрятанные окна.
const Scratchpad = "__i3_scratch"

// Что сделать по win+w.
const (
	toggleOpen  = iota // открыть
	toggleHide         // спрятать
	toggleBring        // перенести на этот стол
	toggleShow         // достать из scratchpad
	toggleFocus        // уже здесь: только дать фокус (clock --show)
)

// decide — что сделать по win+w (hide — можно ли прятать): по дереву окон
// sway. Для переноса — какое окно и на какой стол.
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

// toggle — win+w (hide) или clock --show (не прячет). Без sway узнать,
// где окно, нельзя — тогда просто открыть (уже открытое systemd второй раз
// не запустит).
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
	var cmd string
	switch what {
	case toggleOpen:
		return start()
	case toggleHide:
		return swaymsg(sock, fmt.Sprintf("[con_id=%d] move scratchpad", id))
	case toggleShow:
		cmd = fmt.Sprintf("[con_id=%d] scratchpad show", id)
	case toggleFocus:
		return swaymsg(sock, fmt.Sprintf("[con_id=%d] focus", id))
	default:
		cmd = fmt.Sprintf("[con_id=%d] move container to workspace %s, focus", id, quote(ws))
	}
	if err := swaymsg(sock, cmd); err != nil {
		return err
	}
	// На новом столе (может, и на другом мониторе) — на своё место.
	if tree, err := swayTree(sock); err == nil {
		if w, at, ok := find(tree, func(n swayNode) bool { return n.ID == id }); ok && w.floating {
			moveTo(sock, w, at)
		}
	}
	return nil
}

// quote — имя рабочего стола в кавычках для команды sway.
func quote(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
}
