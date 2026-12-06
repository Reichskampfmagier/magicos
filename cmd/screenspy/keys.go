package main

import (
	"fmt"
	"os"
	"path/filepath"

	"magicos/internal/screenspy"
)

// keysList — клавиши действий: своя помечена звёздочкой.
func keysList() error {
	s, err := screenspy.Load()
	if err != nil {
		return err
	}
	for _, a := range screenspy.Actions {
		mark := ""
		if _, own := s.Keys[a]; own {
			mark = " *"
		}
		fmt.Printf("%-7s %s%s\n", a, s.Key(a), mark)
	}
	return nil
}

// keySet — назначить действию сочетание (combo == "" — вернуть клавишу по
// умолчанию).
func keySet(action, combo string) error {
	s, err := screenspy.Load()
	if err != nil {
		return err
	}
	return changeKey(&s, screenspy.Action(action), combo)
}

// changeKey — сменить клавишу действия a в настройках s. Сначала клавиша
// меняется в работающем sway: не принял — ничего не сохраняется и старая
// клавиша возвращается. Потом — настройки и файл, который sway подключает
// при входе. combo == "" — клавиша по умолчанию.
func changeKey(s *screenspy.Settings, a screenspy.Action, combo string) error {
	if combo == "" {
		combo = screenspy.DefaultKeys[a]
	}
	next := *s
	next.Keys = map[screenspy.Action]string{}
	for k, v := range s.Keys {
		next.Keys[k] = v
	}
	old := next.Key(a)
	if err := next.SetKey(a, combo); err != nil {
		return err
	}
	if now := next.Key(a); now != old {
		if err := applyKey(a, old, now); err != nil {
			return err
		}
	}
	if err := screenspy.Save(next); err != nil {
		return err
	}
	*s = next
	return writeKeysConf(next)
}

// applyKey — сменить клавишу в работающем sway. Старой привязки может и не
// быть (пакет только поставили, sway ещё не перечитал конфиг) — это не
// ошибка. Новую sway не принял — старая возвращается.
func applyKey(a screenspy.Action, old, now string) error {
	_ = screenspy.Swaymsg(screenspy.UnbindCmd(old))
	if err := screenspy.Swaymsg(screenspy.BindCmd(a, now)); err != nil {
		_ = screenspy.Swaymsg(screenspy.BindCmd(a, old))
		return fmt.Errorf("sway did not accept %s", now)
	}
	return nil
}

// writeKeysConf — файл переназначенных клавиш для sway (include).
func writeKeysConf(s screenspy.Settings) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	return screenspy.WriteFile(filepath.Join(home, screenspy.ConfDir, screenspy.KeysFile), []byte(screenspy.KeysConf(s)))
}
