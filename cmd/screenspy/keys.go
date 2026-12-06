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
// умолчанию). Сначала клавиша меняется в работающем sway: не принял — ничего
// не сохраняется и старая клавиша возвращается. Потом — настройки и файл,
// который sway подключает при входе.
func keySet(action, combo string) error {
	a := screenspy.Action(action)
	s, err := screenspy.Load()
	if err != nil {
		return err
	}
	if combo == "" {
		combo = screenspy.DefaultKeys[a]
	}
	old := s.Key(a)
	if err := s.SetKey(a, combo); err != nil {
		return err
	}
	now := s.Key(a)
	if now != old {
		if err := applyKey(a, old, now); err != nil {
			return err
		}
	}
	if err := screenspy.Save(s); err != nil {
		return err
	}
	return writeKeysConf(s)
}

// applyKey — сменить клавишу в работающем sway. Старой привязки может и не
// быть (пакет только поставили, sway ещё не перечитал конфиг) — это не
// ошибка. Новую sway не принял — старая возвращается.
func applyKey(a screenspy.Action, old, now string) error {
	_ = screenspy.Swaymsg(screenspy.UnbindCmd(old))
	if err := screenspy.Swaymsg(screenspy.BindCmd(a, now)); err != nil {
		_ = screenspy.Swaymsg(screenspy.BindCmd(a, old))
		return fmt.Errorf("sway did not accept %s: %w", now, err)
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
