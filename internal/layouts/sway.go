package layouts

import (
	"fmt"
	"strings"
)

// Список раскладок переживает сеанс в файле настроек sway: его подключает
// /etc/sway/config.d/50-magicos-layout.conf (include). Путь — именно
// ~/.config: так он записан в include.

// ConfDir — каталог настроек MagicOS в домашнем каталоге.
const ConfDir = ".config/magicos"

// LayoutFile — файл раскладок в ConfDir, в синтаксисе sway.
const LayoutFile = "layout.conf"

// SwayConf — содержимое файла раскладок ~/.config/magicos/layout.conf:
// раскладки ls и что делает win+space. Пишут layouttool и установщик.
func SwayConf(ls []Layout, radial bool) string {
	names := make([]string, len(ls))
	vars := make([]string, len(ls))
	for i, l := range ls {
		names[i], vars[i] = l.Layout, l.Variant
	}
	return "# Раскладки клавиатуры. Пишет layouttool — правьте лучше в нём.\n" +
		"input type:keyboard {\n" +
		fmt.Sprintf("\txkb_layout \"%s\"\n", strings.Join(names, ",")) +
		fmt.Sprintf("\txkb_variant \"%s\"\n", strings.Join(vars, ",")) +
		"}\n" + strings.Join(WinSpace(radial), "\n") + "\n"
}

// WinSpace — что делает win+space. При включённом круговом меню — два
// сигнала для него (nop: sway ничего не делает, сигнал слышит quickshell,
// dist/quickshell/magicos/LayoutMenu.qml): нажатие — показать меню,
// отпускание — выбор (а если меню не успело появиться — следующая
// раскладка, как без меню). --no-repeat:
// без него sway, пока клавиши зажаты, повторяет сигнал с частотой
// автоповтора. Выключено — следующая раскладка. --no-warn в обоих
// случаях: строка заменяет win+space из 50-magicos-layout.conf (даже
// такой же), и без флага sway при каждой загрузке показывает об этом
// предупреждение.
func WinSpace(radial bool) []string {
	if radial {
		return []string{
			"bindsym --no-repeat --no-warn --to-code Mod4+space nop magicos-layoutmenu open",
			"bindsym --release Mod4+space nop magicos-layoutmenu release",
		}
	}
	return []string{"bindsym --no-warn --to-code Mod4+space input type:keyboard xkb_switch_layout next"}
}
