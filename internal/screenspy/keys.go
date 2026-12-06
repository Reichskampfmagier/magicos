package screenspy

import (
	"fmt"
	"strings"
)

// Action — действие на горячей клавише.
type Action string

const (
	AreaClip   Action = "area"   // зона → файл и буфер обмена
	AreaEdit   Action = "edit"   // зона → редактор (swappy)
	Full       Action = "full"   // весь экран → файл
	RecordKey  Action = "record" // запись: старт и стоп
	ReplaySave Action = "save"   // сохранить повтор
)

// Actions — все действия по порядку.
var Actions = []Action{AreaClip, AreaEdit, Full, RecordKey, ReplaySave}

// DefaultKeys — клавиши по умолчанию: как было в конфиге sway автора, плюс
// запись. Те же стоят в dist/sway/config.d/50-magicos-screenspy.conf.
var DefaultKeys = map[Action]string{
	AreaClip:   "Print",
	AreaEdit:   "Ctrl+Print",
	Full:       "Shift+Print",
	RecordKey:  "Ctrl+Shift+Print",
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
	case RecordKey:
		return Bin + " record toggle"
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

// KeysFile — файл переназначенных клавиш в ConfDir. Его подключает
// /etc/sway/config.d/50-magicos-screenspy.conf (include): нет файла —
// остаются клавиши по умолчанию.
const KeysFile = "screenspy-keys.conf"

// KeysConf — текст KeysFile: для каждого переназначенного действия
// снимается клавиша по умолчанию и ставится своя. --no-warn — новая клавиша
// может быть уже занята (CLAUDE.md: иначе sway показывает предупреждение).
func KeysConf(s Settings) string {
	var b strings.Builder
	b.WriteString("# Клавиши screenspy, переназначенные в утилите. Файл пишет screenspy, руками не править.\n")
	for _, a := range Actions {
		if k := s.Key(a); k != DefaultKeys[a] {
			fmt.Fprintf(&b, "unbindsym %s\n", DefaultKeys[a])
		}
	}
	for _, a := range Actions {
		if k := s.Key(a); k != DefaultKeys[a] {
			fmt.Fprintf(&b, "bindsym --no-warn %s exec %s\n", k, a.Command())
		}
	}
	return b.String()
}

// BindCmds — команды swaymsg, которые сразу, без перезагрузки sway, меняют
// клавишу действия a с old на new.
func BindCmds(a Action, old, new string) []string {
	return []string{
		"unbindsym " + old,
		"bindsym --no-warn " + new + " exec " + a.Command(),
	}
}
