package wifi

import (
	"os"
	"path/filepath"
	"strings"
)

// Блокировка радио — rfkill. Аппаратная (hard) — переключатель или клавиша
// на ноутбуке, программно её не снять. Программная (soft) — её ставят и
// снимают программы. Каждый модуль Wi-Fi (phy0…) — со своей записью в
// /sys/class/ieee80211/<phy>/rfkill*/.

// rfkill — блокировка одного модуля.
type rfkill struct{ Soft, Hard bool }

// sysRoot — откуда читать sysfs (тесты подменяют).
var sysRoot = "/sys"

// readRfkill — блокировки всех модулей Wi-Fi: имя модуля → блокировка.
func readRfkill() map[string]rfkill {
	res := map[string]rfkill{}
	dirs, _ := filepath.Glob(filepath.Join(sysRoot, "class/ieee80211/*/rfkill*"))
	for _, d := range dirs {
		phy := filepath.Base(filepath.Dir(d))
		res[phy] = rfkill{Soft: readFlag(d, "soft"), Hard: readFlag(d, "hard")}
	}
	return res
}

func readFlag(dir, name string) bool {
	b, err := os.ReadFile(filepath.Join(dir, name))
	return err == nil && strings.TrimSpace(string(b)) == "1"
}

// watchRfkill вызывает changed при каждом событии rfkill: блокировку
// поставили или сняли. /dev/rfkill читается без прав. Не открылся —
// просто не следим (iwd всё равно пришлёт сигнал о выключенном модуле).
func watchRfkill(changed func()) {
	f, err := os.Open("/dev/rfkill")
	if err != nil {
		return
	}
	defer f.Close()
	buf := make([]byte, 64) // одно событие за чтение; размер зависит от ядра
	for {
		if _, err := f.Read(buf); err != nil {
			return
		}
		changed()
	}
}
