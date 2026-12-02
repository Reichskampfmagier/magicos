package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strings"
)

// Раскладки ведёт sway: утилита читает их через get_inputs и меняет
// командами input. Касается всех клавиатур сразу (type:keyboard).

// swayKeyboard — нужное из get_inputs.
type swayKeyboard struct {
	Type   string   `json:"type"`
	Names  []string `json:"xkb_layout_names"`
	Active int      `json:"xkb_active_layout_index"`
}

// keyboard — первая клавиатура с раскладками: настройки type:keyboard
// у всех одни.
func keyboard(inputs []swayKeyboard) (swayKeyboard, bool) {
	for _, in := range inputs {
		if in.Type == "keyboard" && len(in.Names) > 0 {
			return in, true
		}
	}
	return swayKeyboard{}, false
}

// readSway — раскладки sway сейчас: их имена и какая включена.
func readSway() (swayKeyboard, error) {
	out, err := exec.Command("swaymsg", "-r", "-t", "get_inputs").Output()
	if err != nil {
		return swayKeyboard{}, errors.New("sway is not running")
	}
	var inputs []swayKeyboard
	if err := json.Unmarshal(out, &inputs); err != nil {
		return swayKeyboard{}, err
	}
	k, ok := keyboard(inputs)
	if !ok {
		return swayKeyboard{}, errors.New("no keyboard")
	}
	return k, nil
}

// applyCmds — команды sway, ставящие список ls. Сначала вариант
// сбрасывается: sway не примет раскладку, которой нет (например, старый
// вариант у нового кода), и тогда не изменится ничего. Последней —
// включить раскладку active.
func applyCmds(ls []layout, active int) []string {
	names := make([]string, len(ls))
	vars := make([]string, len(ls))
	for i, l := range ls {
		names[i], vars[i] = l.Layout, l.Variant
	}
	cmds := []string{
		`input type:keyboard xkb_variant ""`,
		fmt.Sprintf(`input type:keyboard xkb_layout "%s"`, strings.Join(names, ",")),
	}
	if v := strings.Join(vars, ","); strings.Trim(v, ",") != "" {
		cmds = append(cmds, fmt.Sprintf(`input type:keyboard xkb_variant "%s"`, v))
	}
	return append(cmds, switchCmd(active))
}

// switchCmd — команда sway, включающая раскладку номер i.
func switchCmd(i int) string { return fmt.Sprintf("input type:keyboard xkb_switch_layout %d", i) }

// swaymsg выполняет команды по одной: если одна не прошла, дальше не идём.
func swaymsg(cmds ...string) error {
	for _, c := range cmds {
		out, err := exec.Command("swaymsg", "-r", c).Output()
		if msg := swayError(out); msg != "" {
			return errors.New(msg)
		}
		if err != nil {
			return errors.New("sway is not running")
		}
	}
	return nil
}

// swayError — текст ошибки из ответа sway; пусто — всё прошло.
func swayError(out []byte) string {
	var res []struct {
		Success bool   `json:"success"`
		Error   string `json:"error"`
	}
	if json.Unmarshal(out, &res) != nil {
		return ""
	}
	for _, r := range res {
		if !r.Success {
			if r.Error == "" {
				return "sway refused"
			}
			return r.Error
		}
	}
	return ""
}

// swayEvent — событие sway (swaymsg -t subscribe): смена раскладки.
type swayEvent struct {
	Change string       `json:"change"`
	Input  swayKeyboard `json:"input"`
}

// keyboard — клавиатура после смены раскладки, если это она.
func (e swayEvent) keyboard() (swayKeyboard, bool) {
	return e.Input, e.Input.Type == "keyboard" && len(e.Input.Names) > 0
}

// subscribe следит за событиями sway types (например, input). Когда
// sway закрыл поток, канал закрывается.
func subscribe(types ...string) (<-chan swayEvent, error) {
	list, _ := json.Marshal(types)
	cmd := exec.Command("swaymsg", "-r", "-m", "-t", "subscribe", string(list))
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	ch := make(chan swayEvent)
	go func() {
		defer close(ch)
		dec := json.NewDecoder(out)
		for {
			var ev swayEvent
			if dec.Decode(&ev) != nil {
				cmd.Wait()
				return
			}
			if ev.Change != "" { // первый ответ — {"success": true}
				ch <- ev
			}
		}
	}()
	return ch, nil
}
