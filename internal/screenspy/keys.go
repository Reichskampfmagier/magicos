package screenspy

import (
	"errors"
	"fmt"
	"strings"
)

// Action — действие на горячей клавише.
type Action string

const (
	AreaClip   Action = "area"       // зона → файл и буфер обмена
	AreaEdit   Action = "edit"       // зона → редактор (swappy)
	Full       Action = "full"       // весь экран → файл
	RecordOne  Action = "record"     // запись монитора с фокусом: старт и стоп
	RecordAll  Action = "record-all" // запись всех мониторов: старт и стоп
	ReplaySave Action = "save"       // сохранить повтор
)

// Actions — все действия по порядку.
var Actions = []Action{AreaClip, AreaEdit, Full, RecordOne, RecordAll, ReplaySave}

// DefaultKeys — клавиши по умолчанию: как было в конфиге sway автора, плюс
// запись (win+ctrl — монитор с фокусом, win+shift — все). Те же стоят в
// dist/sway/config.d/50-magicos-screenspy.conf.
var DefaultKeys = map[Action]string{
	AreaClip:   "Print",
	AreaEdit:   "Ctrl+Print",
	Full:       "Shift+Print",
	RecordOne:  "Mod4+Ctrl+Print",
	RecordAll:  "Mod4+Shift+Print",
	ReplaySave: "Mod4+Print",
}

// Valid — известное ли действие.
func (a Action) Valid() bool {
	_, ok := DefaultKeys[a]
	return ok
}

// Bin — screenspy в установленной системе.
const Bin = "/usr/bin/screenspy"

// Command — что выполняет sway по клавише действия.
func (a Action) Command() string {
	switch a {
	case RecordOne:
		return Bin + " record toggle"
	case RecordAll:
		return Bin + " record toggle-all"
	case ReplaySave:
		return Bin + " save"
	default:
		return Bin + " shot " + string(a)
	}
}

// Key — клавиша действия: своя или по умолчанию.
func (s Settings) Key(a Action) string {
	if k := s.Keys[a]; k != "" {
		return k
	}
	return DefaultKeys[a]
}

// Модификаторы sway в постоянном порядке: так одно и то же сочетание всегда
// записано одинаково, и занятую клавишу легко узнать.
var modOrder = []string{"Mod4", "Ctrl", "Alt", "Shift"}

// modAlias — как ещё называют модификаторы.
var modAlias = map[string]string{
	"mod4": "Mod4", "super": "Mod4", "win": "Mod4", "meta": "Mod4",
	"ctrl": "Ctrl", "control": "Ctrl",
	"alt": "Alt", "mod1": "Alt",
	"shift": "Shift",
}

// ErrBadKey — сочетание не разобрать.
var ErrBadKey = errors.New("bad key combination")

// NormalizeKey — сочетание в виде sway: модификаторы по порядку, затем
// клавиша; одна буква — строчная («mod4+shift+S» → «Mod4+Shift+s»).
func NormalizeKey(combo string) (string, error) {
	parts := strings.Split(strings.TrimSpace(combo), "+")
	key := strings.TrimSpace(parts[len(parts)-1])
	if key == "" || strings.ContainsAny(key, " \t;\"'") {
		return "", ErrBadKey
	}
	if _, isMod := modAlias[strings.ToLower(key)]; isMod {
		return "", ErrBadKey // одни модификаторы — не сочетание
	}
	if len([]rune(key)) == 1 {
		key = strings.ToLower(key)
	}
	have := map[string]bool{}
	for _, p := range parts[:len(parts)-1] {
		m, ok := modAlias[strings.ToLower(strings.TrimSpace(p))]
		if !ok || have[m] {
			return "", ErrBadKey
		}
		have[m] = true
	}
	var out []string
	for _, m := range modOrder {
		if have[m] {
			out = append(out, m)
		}
	}
	return strings.Join(append(out, key), "+"), nil
}

// SetKey — назначить действию a сочетание combo. Сочетание по умолчанию
// снова становится «своей клавиши нет». Сочетание другого действия —
// ошибка: одна клавиша не может делать два дела.
func (s *Settings) SetKey(a Action, combo string) error {
	if !a.Valid() {
		return fmt.Errorf("unknown action %q", a)
	}
	k, err := NormalizeKey(combo)
	if err != nil {
		return err
	}
	for _, b := range Actions {
		if b != a && strings.EqualFold(s.Key(b), k) {
			return fmt.Errorf("%s is already used by %s", k, b)
		}
	}
	if s.Keys == nil {
		s.Keys = map[Action]string{}
	}
	if strings.EqualFold(k, DefaultKeys[a]) {
		delete(s.Keys, a)
	} else {
		s.Keys[a] = k
	}
	return nil
}

// KeysFile — файл переназначенных клавиш в ConfDir. Его подключает
// /etc/sway/config.d/50-magicos-screenspy.conf (include): нет файла —
// остаются клавиши по умолчанию.
const KeysFile = "screenspy-keys.conf"

// bindFlags — флаги привязок screenspy: --to-code — по месту на клавиатуре,
// буквы работают в любой раскладке; --no-warn — клавиша может быть уже
// занята (тогда sway без этого показывает предупреждение). unbindsym
// находит привязку, только если флаги те же, поэтому они общие.
const bindFlags = "--to-code --no-warn"

// KeysConf — текст KeysFile: у переназначенных действий снимается клавиша
// по умолчанию и ставится своя. Сначала все снятия, потом все привязки:
// новая клавиша одного действия может быть старой клавишей другого.
func KeysConf(s Settings) string {
	var b strings.Builder
	b.WriteString("# Клавиши screenspy, переназначенные в утилите. Файл пишет screenspy, руками не править.\n")
	for _, a := range Actions {
		if s.Key(a) != DefaultKeys[a] {
			fmt.Fprintf(&b, "unbindsym --to-code %s\n", DefaultKeys[a])
		}
	}
	for _, a := range Actions {
		if k := s.Key(a); k != DefaultKeys[a] {
			fmt.Fprintf(&b, "bindsym %s %s exec %s\n", bindFlags, k, a.Command())
		}
	}
	return b.String()
}

// UnbindCmd, BindCmd — команды swaymsg, которые меняют клавишу сразу, без
// перезагрузки sway.
func UnbindCmd(key string) string { return "unbindsym --to-code " + key }
func BindCmd(a Action, key string) string {
	return "bindsym " + bindFlags + " " + key + " exec " + a.Command()
}
