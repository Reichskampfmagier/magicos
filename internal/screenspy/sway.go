package screenspy

import (
	"encoding/json"
	"os/exec"
	"strings"
)

// Output — монитор из sway.
type Output struct {
	Name    string `json:"name"`
	Active  bool   `json:"active"`
	Focused bool   `json:"focused"`
}

// Outputs — подключённые мониторы по порядку sway. Имён в коде нет: какие
// есть — такие и показываем.
func Outputs() ([]Output, error) {
	out, err := exec.Command("swaymsg", "-r", "-t", "get_outputs").Output()
	if err != nil {
		return nil, err
	}
	return parseOutputs(out)
}

// parseOutputs — включённые мониторы из ответа get_outputs.
func parseOutputs(b []byte) ([]Output, error) {
	var all []Output
	if err := json.Unmarshal(b, &all); err != nil {
		return nil, err
	}
	var res []Output
	for _, o := range all {
		if o.Active && ValidOutput(o.Name) {
			res = append(res, o)
		}
	}
	return res, nil
}

// Focused — монитор с фокусом; нет такого — первый; нет мониторов — "".
func Focused(outs []Output) string {
	for _, o := range outs {
		if o.Focused {
			return o.Name
		}
	}
	if len(outs) > 0 {
		return outs[0].Name
	}
	return ""
}

// ValidOutput — годится ли имя монитора в имя службы (magicos-replay@<имя>):
// только знаки, которые systemd берёт в имя юнита без экранирования. Имена
// мониторов sway (HDMI-A-1, DP-2, eDP-1) такие и есть.
func ValidOutput(name string) bool {
	if name == "" || len(name) > 64 {
		return false
	}
	for _, r := range name {
		ok := r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' ||
			r == '-' || r == '_' || r == '.' || r == ':'
		if !ok {
			return false
		}
	}
	return true
}

// Swaymsg — выполнить команды sway одним вызовом.
func Swaymsg(cmds ...string) error {
	if len(cmds) == 0 {
		return nil
	}
	return exec.Command("swaymsg", strings.Join(cmds, "; ")).Run()
}
