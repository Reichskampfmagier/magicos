package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"magicos/internal/layouts"
)

// Список раскладок переживает сеанс в файле настроек sway: его подключает
// /etc/sway/config.d/50-magicos-layout.conf (include), поэтому при входе
// sway ставит раскладки сам. Свой конфиг sway пользователя не трогаем.
// Путь — именно ~/.config: так он записан в include, а XDG_CONFIG_HOME
// sway при чтении конфига может и не знать.

// ConfDir — каталог настроек MagicOS в домашнем каталоге.
const ConfDir = ".config/magicos"

// Файлы утилиты в ConfDir.
const (
	LayoutFile  = "layout.conf"    // раскладки — в синтаксисе sway
	RadialFile  = "layout-radial"  // «on» или «off»: смена раскладки круговым меню
	InfieldFile = "layout-infield" // «on» или «off»: подпись раскладки прямо в поле (--indicator)
)

func confPath(name string) (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ConfDir, name), nil
}

// layoutConf — содержимое файла раскладок.
func layoutConf(ls []layout, radial bool) string {
	names := make([]string, len(ls))
	vars := make([]string, len(ls))
	for i, l := range ls {
		names[i], vars[i] = l.Layout, l.Variant
	}
	return "# Раскладки клавиатуры. Пишет layouttool — правьте лучше в нём.\n" +
		"input type:keyboard {\n" +
		fmt.Sprintf("\txkb_layout \"%s\"\n", strings.Join(names, ",")) +
		fmt.Sprintf("\txkb_variant \"%s\"\n", strings.Join(vars, ",")) +
		"}\n" + strings.Join(winSpace(radial), "\n") + "\n"
}

// winSpace — что делает win+space. При включённом круговом меню — два
// сигнала для него (nop: sway ничего не делает, сигнал слышит quickshell,
// dist/quickshell/magicos/LayoutMenu.qml): нажатие — показать меню,
// отпускание — выбор (а если меню не успело появиться — следующая
// раскладка, как без меню). --no-repeat:
// без него sway, пока клавиши зажаты, повторяет сигнал с частотой
// автоповтора. --no-warn: эта строка заменяет win+space из
// 50-magicos-layout.conf, и без флага sway при каждой перезагрузке
// показывает об этом предупреждение. Выключено — следующая раскладка.
func winSpace(radial bool) []string {
	if radial {
		return []string{
			"bindsym --no-repeat --no-warn --to-code Mod4+space nop magicos-layoutmenu open",
			"bindsym --release Mod4+space nop magicos-layoutmenu release",
		}
	}
	return []string{"bindsym --to-code Mod4+space input type:keyboard xkb_switch_layout next"}
}

// unbindRelease — убрать сигнал отпускания (когда меню выключают).
const unbindRelease = "unbindsym --release Mod4+space"

// parseLayoutConf — коды и варианты из файла раскладок (своего же формата).
func parseLayoutConf(s string) (names, vars []string) {
	for _, l := range strings.Split(s, "\n") {
		f := strings.Fields(l)
		if len(f) != 2 {
			continue
		}
		v := strings.Split(strings.Trim(f[1], `"`), ",")
		switch f[0] {
		case "xkb_layout":
			names = v
		case "xkb_variant":
			vars = v
		}
	}
	return names, vars
}

// loadLayouts — сохранённый список раскладок. ok=false — файла ещё нет
// (тогда список берётся у sway).
func loadLayouts(cat []layout) (ls []layout, ok bool, err error) {
	p, err := confPath(LayoutFile)
	if err != nil {
		return nil, false, err
	}
	b, err := os.ReadFile(p)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	names, vars := parseLayoutConf(string(b))
	for i, n := range names {
		if n == "" {
			continue
		}
		v := ""
		if i < len(vars) {
			v = vars[i]
		}
		l, found := layouts.ByID(cat, n, v)
		if !found {
			l = layout{Layout: n, Variant: v, Short: n} // нет в каталоге — хотя бы код
			l.Desc = l.ID()
		}
		ls = append(ls, l)
	}
	return ls, len(ls) > 0, nil
}

// fromSway — список раскладок по именам, которые сообщил sway.
func fromSway(cat []layout, names []string) []layout {
	var ls []layout
	for _, n := range names {
		if l, ok := layouts.ByDesc(cat, n); ok {
			ls = append(ls, l)
		} else {
			ls = append(ls, layout{Layout: "?", Desc: n})
		}
	}
	return ls
}

// saveLayouts записывает список раскладок и что делает win+space.
func saveLayouts(ls []layout, radial bool) error {
	p, err := confPath(LayoutFile)
	if err != nil {
		return err
	}
	return writeFile(p, layoutConf(ls, radial))
}

// loadFlag — включена ли настройка из файла name (ConfDir): «on» или
// «off», по умолчанию — off.
func loadFlag(name string) bool {
	p, err := confPath(name)
	if err != nil {
		return false
	}
	b, _ := os.ReadFile(p)
	return strings.TrimSpace(string(b)) == "on"
}

func saveFlag(name string, on bool) error {
	p, err := confPath(name)
	if err != nil {
		return err
	}
	v := "off\n"
	if on {
		v = "on\n"
	}
	return writeFile(p, v)
}

// writeFile пишет файл целиком или не пишет вовсе: через временный файл
// рядом и переименование.
func writeFile(path, data string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.WriteString(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp.Name(), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
