package main

// info.go — откуда берётся каждая строка сводки. Всё читается из системы:
// /proc, /sys, D-Bus и штатные утилиты (swaymsg, pactl, lsblk). Своего
// состояния нет; на диск пишется только кэш планок памяти (см. dimm.go).
//
// Коллектор возвращает список значений: обычно одно, но у того, чего
// несколько (диски, мониторы, сетевые интерфейсы), — по одному на строку.
// Пустое значение строку отсекает: нет данных — нет строки.

import (
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"
	"golang.org/x/sys/unix"
)

// collector — один ключ сводки и способ получить его значение. static —
// значение не меняется за время сеанса (дистрибутив, ядро, плата):
// собирается один раз при старте; остальное обновляется каждый тик.
// tab — вкладка: 0 — system (столбик сводки), 1 — hardware (столбик
// конфигурации пк справа от миниатюры).
type collector struct {
	key    string
	static bool
	tab    int
	fn     func() []string
	// keysFn — подписи строк значения, если они не «ключ» да ключа:
	// у диска подпись своя у каждой точки монтирования (disk(/),
	// disk(/home)). nil — подписи обычные: ключ, а значений несколько —
	// ключ с номером (display1, display2).
	keysFn func() []string
}

// collectors — порядок строк сводки. Сверху — заголовок «кто и где»
// (whoami), он рисуется отдельно, не коллектором. Железо (tab: 1) —
// вкладка hardware: столбик справа от миниатюры; порядок строк столбика
// — как в старом правом столбике конфигурации.
func collectors() []collector {
	return []collector{
		{key: "os", static: true, fn: distro},
		{key: "kernel", static: true, fn: kernel},
		{key: "arch", static: true, fn: arch},
		{key: "uptime", fn: uptime},
		{key: "shell", static: true, fn: shell},
		{key: "terminal", static: true, fn: terminal},
		{key: "wm", static: true, fn: wm},
		{key: "layout", fn: layout},
		{key: "packages", fn: packages},
		{key: "disk", fn: diskUsage, keysFn: diskMountKeys},
		{key: "wifi", fn: wifiNet},
		{key: "ethernet", fn: ethNet},
		{key: "display", fn: display},
		{key: "battery", fn: battery},
		{key: "timezone", static: true, fn: tzValue},
		// Железо — вкладка hardware.
		{key: "board", static: true, tab: 1, fn: board},
		{key: "bios", static: true, tab: 1, fn: bios},
		{key: "cpu", static: true, tab: 1, fn: cpuModel},
		{key: "cpu freq", tab: 1, fn: cpuFreq},
		{key: "cpu temp", tab: 1, fn: cpuTemp},
		{key: "gpu", static: true, tab: 1, fn: gpus},
		{key: "memory", tab: 1, fn: memory},
		{key: "dimm", tab: 1, fn: dimm},
		{key: "drives", static: true, tab: 1, fn: drives},
	}
}

// ── Система ──────────────────────────────────────────────────────────────

// userName — кто за машиной: имя из базы пользователей системы, не из
// переменной окружения: оно есть в любом сеансе.
func userName() []string {
	me, err := user.Current()
	if err != nil || me.Username == "" {
		return nil
	}
	return []string{me.Username}
}

// machineName — как компьютер зовётся в сети.
func machineName() []string {
	host, err := os.Hostname()
	if err != nil || host == "" {
		return nil
	}
	return []string{host}
}

// whoami — «pzgr@MWM-2»: кто за машиной и как она зовётся. Это заголовок
// сводки (решение автора: вместо строк user и machine). Нет имени — только
// хост, нет хоста — только имя.
func whoami() string {
	var u, h string
	if v := userName(); len(v) > 0 {
		u = v[0]
	}
	if v := machineName(); len(v) > 0 {
		h = v[0]
	}
	switch {
	case u != "" && h != "":
		return u + "@" + h
	case u != "":
		return u
	default:
		return h
	}
}

func distro() []string {
	data, err := os.ReadFile("/etc/os-release")
	if err != nil {
		return nil
	}
	for _, line := range strings.Split(string(data), "\n") {
		if v, ok := strings.CutPrefix(line, "PRETTY_NAME="); ok {
			return []string{strings.Trim(strings.TrimSpace(v), `"`)}
		}
	}
	return nil
}

func kernel() []string {
	var u unix.Utsname
	if err := unix.Uname(&u); err != nil {
		return nil
	}
	return []string{unameStr(u.Release[:])}
}

func arch() []string {
	var u unix.Utsname
	if err := unix.Uname(&u); err != nil {
		return nil
	}
	return []string{unameStr(u.Machine[:])}
}

// unameStr — строка из поля unix.Utsname ([65]byte, нуль-терминированное).
func unameStr(a []byte) string {
	for i, c := range a {
		if c == 0 {
			return string(a[:i])
		}
	}
	return string(a)
}

func uptime() []string {
	data, err := os.ReadFile("/proc/uptime")
	if err != nil {
		return nil
	}
	f := strings.Fields(string(data))
	if len(f) == 0 {
		return nil
	}
	secs, err := strconv.ParseFloat(f[0], 64)
	if err != nil {
		return nil
	}
	return []string{formatUptime(time.Duration(secs * float64(time.Second)))}
}

// formatUptime — «3d 4h», «4h 12m», «12m», «45s».
func formatUptime(d time.Duration) string {
	s := int64(d / time.Second) // вниз, не вверх: 59s — ещё не минута
	switch {
	case s >= 86400:
		return fmt.Sprintf("%dd %dh", s/86400, (s%86400)/3600)
	case s >= 3600:
		return fmt.Sprintf("%dh %dm", s/3600, (s%3600)/60)
	case s >= 60:
		return fmt.Sprintf("%dm", s/60)
	default:
		return fmt.Sprintf("%ds", s)
	}
}

func shell() []string {
	sh := os.Getenv("SHELL")
	if sh == "" {
		return nil
	}
	name := filepath.Base(sh)
	out, err := exec.Command(sh, "--version").Output()
	if err != nil {
		return []string{name}
	}
	if v := versionOf(firstLine(string(out))); v != "" {
		return []string{name + " " + v}
	}
	return []string{name}
}

// firstLine — первая непустая строка вывода.
func firstLine(s string) string {
	for _, line := range strings.Split(s, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			return line
		}
	}
	return ""
}

var versionRe = regexp.MustCompile(`\d+\.[\d.]+`)

// versionOf — номер версии из первой строки «--version»: у bash она
// начинается с «GNU bash, version 5.2.37…», у zsh — «zsh 5.9 …».
func versionOf(s string) string {
	if m := versionRe.FindString(s); m != "" {
		return m
	}
	return ""
}

func terminal() []string {
	if os.Getenv("KITTY_WINDOW_ID") != "" || os.Getenv("KITTY_PID") != "" {
		return []string{"kitty"}
	}
	if t := os.Getenv("TERM_PROGRAM"); t != "" {
		return []string{t}
	}
	if t := os.Getenv("TERM"); t != "" {
		return []string{t}
	}
	return nil
}

func wm() []string {
	if os.Getenv("SWAYSOCK") != "" {
		return []string{"sway"}
	}
	return nil
}

// layout — активная раскладка клавиатуры: её называет композитор.
func layout() []string {
	if os.Getenv("SWAYSOCK") == "" {
		return nil
	}
	out, err := exec.Command("swaymsg", "-t", "get_inputs").Output()
	if err != nil {
		return nil
	}
	var inputs []struct {
		Type string `json:"type"`
		XKB  string `json:"xkb_active_layout_name"`
	}
	if err := json.Unmarshal(out, &inputs); err != nil {
		return nil
	}
	for _, in := range inputs {
		if in.Type == "keyboard" && in.XKB != "" {
			return []string{in.XKB}
		}
	}
	return nil
}

// tzValue — часовой пояс: имя зоны и сдвиг от UTC («Europe/Moscow · UTC+3»).
// Имя — из /etc/localtime (timezone), сдвиг — сейчас, с учётом DST.
func tzValue() []string {
	z := timezone()
	if z == "" {
		return nil
	}
	_, off := time.Now().Zone()
	return []string{z + " · " + tzOffset(off)}
}

// tzOffset — сдвиг от UTC: «UTC+3», «UTC-3», «UTC+5:30» (как в clock).
func tzOffset(sec int) string {
	sign := "+"
	if sec < 0 {
		sign, sec = "-", -sec
	}
	s := fmt.Sprintf("UTC%s%d", sign, sec/3600)
	if m := sec % 3600 / 60; m != 0 {
		s += fmt.Sprintf(":%02d", m)
	}
	return s
}

// timezone — имя зоны из /etc/localtime (ссылка на zoneinfo), иначе —
// короткое имя, которое даёт сама Go.
func timezone() string {
	if target, err := os.Readlink("/etc/localtime"); err == nil {
		if _, z, ok := strings.Cut(target, "zoneinfo/"); ok {
			return z
		}
	}
	return time.Local.String()
}

func packages() []string {
	var parts []string
	if ents, err := os.ReadDir("/var/lib/pacman/local"); err == nil {
		n := 0
		for _, e := range ents {
			if e.IsDir() {
				n++
			}
		}
		parts = append(parts, fmt.Sprintf("%d installed", n))
	}
	if t, ok := lastSync(); ok {
		parts = append(parts, "sync "+ago(t))
	}
	return join(parts)
}

// lastSync — время последнего обновления баз pacman (самый свежий файл
// в /var/lib/pacman/sync).
func lastSync() (time.Time, bool) {
	ents, err := os.ReadDir("/var/lib/pacman/sync")
	if err != nil {
		return time.Time{}, false
	}
	var latest time.Time
	found := false
	for _, e := range ents {
		if fi, err := e.Info(); err == nil && (!found || fi.ModTime().After(latest)) {
			latest, found = fi.ModTime(), true
		}
	}
	return latest, found
}

// ago — «3d ago», «5h ago», «2m ago», «now».
func ago(t time.Time) string {
	d := time.Since(t)
	switch {
	case d < time.Minute:
		return "now"
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	default:
		return fmt.Sprintf("%dd ago", int(d.Hours()/24))
	}
}

// diskUsage — занято на каждом разделе: объём и процент. Разделов
// несколько — по значению на каждый; подписи строк даёт diskMountKeys.
func diskUsage() []string {
	ms := mounts()
	out := make([]string, 0, len(ms))
	for _, mp := range ms {
		var st unix.Statfs_t
		if err := unix.Statfs(mp.target, &st); err != nil {
			continue
		}
		total := st.Blocks * uint64(st.Frsize)
		if total == 0 {
			continue
		}
		used := total - st.Bfree*uint64(st.Frsize)
		out = append(out, fmt.Sprintf("%s / %s(%d%%)", humanSize(used), humanSize(total), used*100/total))
	}
	return out
}

// diskMountKeys — подписи строк диска: disk(/), disk(/home)… По одной на
// каждый настоящий раздел (те же mounts, что и у значений).
func diskMountKeys() []string {
	ms := mounts()
	ks := make([]string, len(ms))
	for i, mp := range ms {
		ks[i] = "disk(" + mp.target + ")"
	}
	return ks
}

// mountPoint — настоящий раздел системы: устройство и точка монтирования.
type mountPoint struct{ source, target string }

// mounts — разделы из /proc/self/mounts: только с устройством /dev/...,
// без виртуальных (loop, zram, ram, dm-) и без повторов одной точки
// (bind-монтирования). Порядок — как в файле: обычно от корня.
func mounts() []mountPoint {
	var out []mountPoint
	seen := map[string]bool{}
	for _, line := range strings.Split(readFile("/proc/self/mounts"), "\n") {
		f := strings.Fields(line)
		if len(f) < 2 || !strings.HasPrefix(f[0], "/dev/") {
			continue
		}
		if virtualDisk(filepath.Base(f[0])) {
			continue
		}
		// ESP (/boot/efi) — служебный раздел загрузчика, не место,
		// которое занимает пользователь (решение автора).
		if f[1] == "/boot/efi" {
			continue
		}
		if seen[f[1]] {
			continue
		}
		seen[f[1]] = true
		out = append(out, mountPoint{source: f[0], target: f[1]})
	}
	return out
}

// humanSize — размер в коротком виде: 732M, 1.8T.
func humanSize(b uint64) string {
	const units = "BKMGTPE"
	v := float64(b)
	i := 0
	for v >= 1024 && i < len(units)-1 {
		v /= 1024
		i++
	}
	switch {
	case i == 0:
		return fmt.Sprintf("%dB", b)
	case v < 10:
		return fmt.Sprintf("%.1f%c", v, units[i])
	default:
		return fmt.Sprintf("%.0f%c", v, units[i])
	}
}

// memory — занято ОЗУ: всего и свободно (MemTotal, MemAvailable).
func memory() []string {
	total, ok := meminfoKB("MemTotal")
	if !ok || total == 0 {
		return nil
	}
	avail, _ := meminfoKB("MemAvailable")
	used := total - avail
	pct := used * 100 / total
	return []string{fmt.Sprintf("%s / %s · %d%%", humanSize(used*1024), humanSize(total*1024), pct)}
}

// meminfoKB — значение строки MemTotal/MemAvailable из /proc/meminfo в КиБ.
func meminfoKB(key string) (uint64, bool) {
	for _, line := range strings.Split(readFile("/proc/meminfo"), "\n") {
		if v, ok := strings.CutPrefix(line, key+":"); ok {
			f := strings.Fields(v)
			if len(f) > 0 {
				if n, err := strconv.ParseUint(f[0], 10, 64); err == nil {
					return n, true
				}
			}
		}
	}
	return 0, false
}

const iwdName = "net.connman.iwd"

// ipv4Of — первый глобальный IPv4 интерфейса (не loopback). Нет
// интерфейса или адреса — пустая строка.
func ipv4Of(ifname string) string {
	iface, err := net.InterfaceByName(ifname)
	if err != nil {
		return ""
	}
	addrs, err := iface.Addrs()
	if err != nil {
		return ""
	}
	for _, a := range addrs {
		if ip, ok := a.(*net.IPNet); ok && !ip.IP.IsLoopback() && ip.IP.To4() != nil {
			return ip.IP.String()
		}
	}
	return ""
}

// wifiNet — состояние Wi-Fi через iwd (системная шина, как в
// internal/wifi): «connected <адаптер> <IPv4> <SSID> <модель>» — есть
// подключённая сеть, «off» — адаптер выключен, «idle» — включён, но сети
// нет. iwd не работает — nil, строки нет. Модель рисует глиф по
// слову-состоянию (netValue).
func wifiNet() []string {
	conn, err := dbus.ConnectSystemBus()
	if err != nil {
		return nil
	}
	defer conn.Close()
	var has bool
	if err := conn.BusObject().Call("org.freedesktop.DBus.NameHasOwner", 0, iwdName).Store(&has); err != nil || !has {
		return nil
	}
	var objs map[dbus.ObjectPath]map[string]map[string]dbus.Variant
	if err := conn.Object(iwdName, "/").Call("org.freedesktop.DBus.ObjectManager.GetManagedObjects", dbus.FlagNoAutoStart).Store(&objs); err != nil {
		return nil
	}
	// Адаптер: хоть один включён (Powered), и модель самого адаптера
	// (Model — в конец значения). Станция: подключена ли
	// (Station.State — как в internal/wifi; у Network.Connected может
	// врать), к какой сети (ConnectedNetwork → имя) и на каком
	// интерфейсе (Device.Name — для IPv4).
	powered, name, dev, model := false, "", "", ""
	for _, props := range objs {
		if a, ok := props[iwdName+".Adapter"]; ok {
			if b, _ := a["Powered"].Value().(bool); b {
				powered = true
			}
			if s, _ := a["Model"].Value().(string); s != "" && model == "" {
				model = s
			}
		}
		if st, ok := props[iwdName+".Station"]; ok {
			s, _ := st["State"].Value().(string)
			if s == "connected" || s == "roaming" {
				if d, ok := props[iwdName+".Device"]; ok {
					if dn, _ := d["Name"].Value().(string); dn != "" && dev == "" {
						dev = dn
					}
				}
				if p, ok := st["ConnectedNetwork"].Value().(dbus.ObjectPath); ok {
					if n, ok := objs[dbus.ObjectPath(p)][iwdName+".Network"]; ok {
						if ss, _ := n["Name"].Value().(string); ss != "" && name == "" {
							name = ss
						}
					}
				}
			}
		}
	}
	switch {
	case name != "":
		// Имя сети (SSID) в значение не попадает — решение автора; нужно
		// только для состояния «connected».
		parts := []string{"connected"}
		if dev != "" {
			parts = append(parts, dev)
		}
		if ip := ipv4Of(dev); ip != "" {
			parts = append(parts, ip)
		}
		if model != "" {
			parts = append(parts, model)
		}
		return []string{strings.Join(parts, " ")}
	case powered:
		return []string{"idle"}
	case len(objs) > 0:
		return []string{"off"}
	}
	return nil
}

// ── Железо ───────────────────────────────────────────────────────────────
// Функции этого раздела — вкладка hardware: столбик конфигурации пк
// справа от миниатюры (tab: 1 в collectors()). Данные же миниатюры
// (видеокарты, накопители, планки) читаются теми же функциями.

func board() []string {
	var parts []string
	for _, f := range []string{"sys_vendor", "board_name", "board_version"} {
		if v := dmi(f); v != "" {
			parts = append(parts, v)
		}
	}
	return join(parts)
}

func bios() []string {
	var parts []string
	for _, f := range []string{"bios_vendor", "bios_version", "bios_date"} {
		if v := dmi(f); v != "" {
			parts = append(parts, v)
		}
	}
	return join(parts)
}

// dmi — одно поле /sys/class/dmi/id. Часть полей читается только с root:
// ошибка — пустое значение, строка просто отсеется.
func dmi(file string) string {
	data, err := os.ReadFile("/sys/class/dmi/id/" + file)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}

// join — значения в одну строку через « · » (одна строка на ключ).
func join(parts []string) []string {
	if len(parts) == 0 {
		return nil
	}
	return []string{strings.Join(parts, " · ")}
}

func cpuModel() []string {
	model := ""
	// model name — первая строка такого вида в /proc/cpuinfo.
	if data, err := os.ReadFile("/proc/cpuinfo"); err == nil {
		for _, line := range strings.Split(string(data), "\n") {
			if v, ok := strings.CutPrefix(line, "model name"); ok {
				model = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(v), ":"))
				break
			}
		}
	}
	threads := cpuCount("/sys/devices/system/cpu/cpu[0-9]*")
	cores := physicalCores()
	var parts []string
	if model != "" {
		parts = append(parts, model)
	}
	if cores > 0 {
		parts = append(parts, fmt.Sprintf("%d cores", cores))
	}
	if threads > 0 {
		parts = append(parts, fmt.Sprintf("%d threads", threads))
	}
	return join(parts)
}

// readFile — содержимое файла или "".
func readFile(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return string(data)
}

// cpuCount — сколько процессоров насчитала система.
func cpuCount(glob string) int {
	dirs, err := filepath.Glob(glob)
	if err != nil {
		return 0
	}
	return len(dirs)
}

// physicalCores — уникальные пары (physical_package_id, core_id): столько
// физических ядер. У гибридных CPU (P+E) core_id у E-ядер свои — пара всё
// равно различает ядра. Топологии нет — 0 (строка отсеется).
func physicalCores() int {
	type pair struct{ pkg, core string }
	seen := map[pair]bool{}
	dirs, err := filepath.Glob("/sys/devices/system/cpu/cpu[0-9]*/topology")
	if err != nil {
		return 0
	}
	for _, d := range dirs {
		pkg := strings.TrimSpace(readFile(d + "/physical_package_id"))
		core := strings.TrimSpace(readFile(d + "/core_id"))
		if pkg == "" && core == "" {
			continue
		}
		seen[pair{pkg, core}] = true
	}
	return len(seen)
}

func cpuFreq() []string {
	// Средняя текущая частота по всем процессорам и governor первого.
	var sum, n int64
	dirs, err := filepath.Glob("/sys/devices/system/cpu/cpu[0-9]*/cpufreq/scaling_cur_freq")
	if err == nil {
		for _, f := range dirs {
			if v, err := strconv.ParseInt(strings.TrimSpace(readFile(f)), 10, 64); err == nil {
				sum += v
				n++
			}
		}
	}
	var parts []string
	if n > 0 {
		ghz := float64(sum/n) / 1e6 // кГц → ГГц
		parts = append(parts, fmt.Sprintf("%.1f GHz", ghz))
	}
	if g := strings.TrimSpace(readFile("/sys/devices/system/cpu/cpu0/cpufreq/scaling_governor")); g != "" {
		parts = append(parts, g)
	}
	return join(parts)
}

// cpuTemp — самая горячая температура процессора (sysfs hwmon: ядра
// coretemp/k10temp/zenpower и похожие). Чипа нет — строки нет.
func cpuTemp() []string {
	chips := []string{"coretemp", "k10temp", "zenpower", "cpu_thermal", "k8temp", "fam15h_power"}
	dirs, err := filepath.Glob("/sys/class/hwmon/hwmon*")
	if err != nil {
		return nil
	}
	for _, d := range dirs {
		name := strings.TrimSpace(readFile(d + "/name"))
		known := false
		for _, c := range chips {
			if strings.HasPrefix(name, c) {
				known = true
				break
			}
		}
		if !known {
			continue
		}
		temps, err := filepath.Glob(d + "/temp[0-9]*_input")
		if err != nil {
			continue
		}
		var max int64 = -1
		found := false
		for _, f := range temps {
			if v, err := strconv.ParseInt(strings.TrimSpace(readFile(f)), 10, 64); err == nil {
				if !found || v > max {
					max, found = v, true
				}
			}
		}
		if found {
			return []string{fmt.Sprintf("%.1f °C", float64(max)/1000)}
		}
	}
	return nil
}

var cardRe = regexp.MustCompile(`^card[0-9]+$`)

// gpuCard — видеокарта: имя (pci.ids, драйвер в конце), путь устройства
// в sysfs (по нему проверяют, встроена ли карта в процессор), вендор и
// PCI-адрес (для сверки с nvidia-smi).
type gpuCard struct {
	name   string
	path   string
	vendor string
	pci    string
}

// gpuCards — все видеокарты: cardN (cardN-DP-1 — это коннектор, а не карта).
func gpuCards() []gpuCard {
	dirs, err := filepath.Glob("/sys/class/drm/card*/device")
	if err != nil {
		return nil
	}
	var out []gpuCard
	for _, d := range dirs {
		if !cardRe.MatchString(filepath.Base(filepath.Dir(d))) {
			continue
		}
		vendor := strings.TrimPrefix(strings.TrimSpace(readFile(d+"/vendor")), "0x")
		device := strings.TrimPrefix(strings.TrimSpace(readFile(d+"/device")), "0x")
		if vendor == "" || device == "" {
			continue
		}
		driver := ""
		if link, err := os.Readlink(d + "/driver"); err == nil {
			driver = filepath.Base(link)
		}
		name := pciName(vendor, device)
		if driver != "" {
			name += " · " + driver
		}
		// PCI-адрес из разрешённого пути: …/pci0000:00/0000:00:01.0/0000:01:00.0.
		pci := ""
		if p, err := filepath.EvalSymlinks(d); err == nil {
			pci = filepath.Base(p)
		}
		out = append(out, gpuCard{name: name, path: d, vendor: vendor, pci: pci})
	}
	return out
}

// gpus — видеокарты: имя устройства из pci.ids и драйвер. Карт несколько —
// по строке на каждую; одинаковые схлопываются.
func gpus() []string {
	var rows []string
	seen := map[string]bool{}
	for _, c := range gpuCards() {
		if seen[c.name] {
			continue
		}
		seen[c.name] = true
		rows = append(rows, c.name)
	}
	return rows
}

// discreteGPUs — классы дискретных карт для миниатюры: встроенные в
// процессор не считаются (решение автора). Одинаковые — один раз, как в
// gpus(). Класс — по дефолтному потреблению (gpuWatts → gpuSizeOf).
func discreteGPUs() []gpuSize {
	seen := map[string]bool{}
	var out []gpuSize
	for _, c := range gpuCards() {
		if seen[c.name] || integrated(c.path) {
			continue
		}
		seen[c.name] = true
		w, ok := gpuWatts(c)
		out = append(out, gpuSizeOf(w, ok))
	}
	return out
}

// integratedGPUs — встроенные в процессор видеокарты для миниатюры: по
// номеру сокета на каждую. В миниатюре это не карта на плате, а подпись,
// линия которой указывает на свой процессор. Одинаковые схлопываются,
// только если стоят в одном сокете.
func integratedGPUs() []int {
	seen := map[string]bool{}
	out := []int{}
	for _, c := range gpuCards() {
		if !integrated(c.path) {
			continue
		}
		socket := gpuSocket(c.path)
		if key := fmt.Sprintf("%s@%d", c.name, socket); !seen[key] {
			seen[key] = true
			out = append(out, socket)
		}
	}
	return out
}

// gpuSocket — номер сокета (с нуля) встроенной видеокарты: NUMA-узел
// устройства (numa_node) → пакет процессоров этого узла
// (physical_package_id) → место пакета среди всех пакетов по возрастанию
// (номера пакетов не обязаны идти подряд с нуля). Не узнать — узел -1, как
// на машинах с одним узлом, — первый сокет.
func gpuSocket(device string) int {
	node, err := strconv.Atoi(strings.TrimSpace(readFile(device + "/numa_node")))
	if err != nil || node < 0 {
		return 0
	}
	ids := func(pattern string) []int {
		files, _ := filepath.Glob(pattern)
		var out []int
		for _, f := range files {
			if n, err := strconv.Atoi(strings.TrimSpace(readFile(f))); err == nil && !slices.Contains(out, n) {
				out = append(out, n)
			}
		}
		slices.Sort(out)
		return out
	}
	mine := ids(fmt.Sprintf("/sys/devices/system/node/node%d/cpu[0-9]*/topology/physical_package_id", node))
	if len(mine) == 0 {
		return 0
	}
	return max(slices.Index(ids("/sys/devices/system/cpu/cpu[0-9]*/topology/physical_package_id"), mine[0]), 0)
}

var (
	nvOnce  sync.Once
	nvWatts map[string]float64 // «шина:устройство.функция» → ватты
)

// nvidiaLimits — дефолтное потребление всех карт NVIDIA одним вызовом:
// nvidia-smi --query-gpu=pci.bus_id,power.default_limit. Нет утилиты или
// вызов не вышло — пустая карта (данные возьмёт hwmon или не возьмёт никто).
func nvidiaLimits() {
	nvOnce.Do(func() {
		nvWatts = map[string]float64{}
		if _, err := exec.LookPath("nvidia-smi"); err != nil {
			return
		}
		out, err := exec.Command("nvidia-smi", "--query-gpu=pci.bus_id,power.default_limit", "--format=csv,noheader,nounits").Output()
		if err != nil {
			return
		}
		for _, line := range strings.Split(string(out), "\n") {
			bus, w, ok := strings.Cut(line, ",")
			if !ok {
				continue
			}
			watts, err := strconv.ParseFloat(strings.TrimSpace(w), 64)
			if err != nil {
				continue
			}
			nvWatts[pciBus(strings.TrimSpace(bus))] = watts
		}
	})
}

// gpuWatts — дефолтное потребление карты в ваттах: NVIDIA — nvidia-smi
// power.default_limit (сверка по PCI-адресу); AMD и прочие — power1_cap
// hwmon устройства карты (микроватты; у AMD по умолчанию равен дефолтному
// лимиту платы). Ни одного источника нет — ok=false (класс станет средним).
func gpuWatts(card gpuCard) (float64, bool) {
	nvidiaLimits()
	if w, ok := nvWatts[pciBus(card.pci)]; ok {
		return w, true
	}
	if dirs, err := filepath.Glob(card.path + "/hwmon/hwmon*/power1_cap"); err == nil {
		for _, f := range dirs {
			if v, err := strconv.ParseFloat(strings.TrimSpace(readFile(f)), 64); err == nil && v > 0 {
				return v / 1e6, true
			}
		}
	}
	return 0, false
}

// pciBus — «шина:устройство.функция» PCI-адреса: домен nvidia-smi пишет
// восемью цифрами («00000000:01:00.0»), sysfs — четырьмя («0000:01:00.0»),
// сравниваем без домена.
func pciBus(addr string) string {
	_, rest, ok := strings.Cut(addr, ":")
	if !ok {
		return addr
	}
	return rest
}

// integrated — видеокарта встроена в процессор: устройство стоит прямо под
// host-мостом (…/pci0000:00/0000:00:02.0), PCIe-порта между ним и мостом
// нет. Дискретная висит на порту: каталог-родитель у неё PCI-адрес
// (…/pci0000:00/0000:00:01.0/0000:01:00.0). Разрешить путь не вышло —
// не встроена: лишняя карта в миниатюре лучше пропавшая.
func integrated(device string) bool {
	p, err := filepath.EvalSymlinks(device)
	if err != nil {
		return false
	}
	return strings.HasPrefix(filepath.Base(filepath.Dir(p)), "pci")
}

var (
	pciOnce  sync.Once
	pciNames map[string]string
)

// pciName — имя устройства из базы pci.ids: «10de:2702» → «AD104 [GeForce
// RTX 4070]». Базы нет — «vendor:device».
func pciName(vendor, device string) string {
	pciOnce.Do(func() { pciNames = parsePCIIDs(readFile("/usr/share/hwdata/pci.ids")) })
	if n, ok := pciNames[vendor+":"+device]; ok {
		return n
	}
	return vendor + ":" + device
}

// parsePCIIDs — база pci.ids: строка вендора «10de  NVIDIA Corporation»,
// под ней устройства с табом «\t2702  имя». Дочерние идентификаторы
// (два таба) пропускаются.
func parsePCIIDs(data string) map[string]string {
	names := map[string]string{}
	vendor := ""
	for _, line := range strings.Split(data, "\n") {
		if line == "" || line[0] == '#' {
			continue
		}
		switch {
		case strings.HasPrefix(line, "\t\t"):
			continue // subvendor/subdevice
		case strings.HasPrefix(line, "\t"):
			if f := strings.Fields(line); len(f) >= 2 && vendor != "" {
				names[vendor+":"+f[0]] = strings.Join(f[1:], " ")
			}
		default:
			if f := strings.Fields(line); len(f) >= 2 {
				vendor = f[0]
			}
		}
	}
	return names
}

func drives() []string {
	if _, err := exec.LookPath("lsblk"); err != nil {
		return nil
	}
	out, err := exec.Command("lsblk", "-J", "-b", "-o", "NAME,SIZE,TYPE,TRAN,MODEL").Output()
	if err != nil {
		return nil
	}
	var data struct {
		BlockDevices []struct {
			Name  string  `json:"name"`
			Size  uint64  `json:"size"`
			Type  string  `json:"type"`
			Tran  *string `json:"tran"`
			Model *string `json:"model"`
		} `json:"blockdevices"`
	}
	if err := json.Unmarshal(out, &data); err != nil {
		return nil
	}
	var rows []string
	for _, d := range data.BlockDevices {
		if d.Type != "disk" || virtualDisk(d.Name) {
			continue
		}
		parts := []string{d.Name}
		if d.Model != nil && *d.Model != "" {
			parts = append(parts, *d.Model)
		}
		parts = append(parts, humanSize(d.Size))
		if d.Tran != nil && *d.Tran != "" {
			parts = append(parts, *d.Tran) // nvme, sata, usb…
		}
		rows = append(rows, strings.Join(parts, " · "))
	}
	return rows
}

// virtualDisk — устройство не настоящее: loop, zram, ram, dm- (LVM/шифрование).
func virtualDisk(name string) bool {
	for _, p := range []string{"loop", "zram", "ram", "dm-"} {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	return false
}

// driveKinds — тип каждого накопителя для миниатюры: «nvme», «ssd», «hdd».
// Считаются только физические диски внутренних шин: usb — внешний, прочие
// (mmc, virtio…) не конфигурация платы. sata делится по rotational: 1 —
// вращающийся диск, 0 — твердотельный.
func driveKinds() []string {
	out, err := exec.Command("lsblk", "-J", "-b", "-o", "NAME,TYPE,TRAN").Output()
	if err != nil {
		return nil
	}
	var data struct {
		BlockDevices []struct {
			Name string  `json:"name"`
			Type string  `json:"type"`
			Tran *string `json:"tran"`
		} `json:"blockdevices"`
	}
	if err := json.Unmarshal(out, &data); err != nil {
		return nil
	}
	var kinds []string
	for _, d := range data.BlockDevices {
		if d.Type != "disk" || virtualDisk(d.Name) || d.Tran == nil {
			continue
		}
		switch *d.Tran {
		case "nvme":
			kinds = append(kinds, "nvme")
		case "sata":
			if strings.TrimSpace(readFile("/sys/block/"+d.Name+"/queue/rotational")) == "1" {
				kinds = append(kinds, "hdd")
			} else {
				kinds = append(kinds, "ssd")
			}
		}
	}
	return kinds
}

// display — мониторы: имя выхода, текущее разрешение и частота (их называет
// композитор). Без композитора строки нет.
func display() []string {
	if os.Getenv("SWAYSOCK") == "" {
		return nil
	}
	out, err := exec.Command("swaymsg", "-t", "get_outputs").Output()
	if err != nil {
		return nil
	}
	var outs []struct {
		Name        string `json:"name"`
		CurrentMode *struct {
			Width   int   `json:"width"`
			Height  int   `json:"height"`
			Refresh int64 `json:"refresh"`
		} `json:"current_mode"`
	}
	if err := json.Unmarshal(out, &outs); err != nil {
		return nil
	}
	var rows []string
	for _, o := range outs {
		if o.CurrentMode == nil || o.CurrentMode.Width == 0 {
			continue
		}
		parts := []string{o.Name, fmt.Sprintf("%dx%d", o.CurrentMode.Width, o.CurrentMode.Height)}
		if hz := formatHz(o.CurrentMode.Refresh); hz != "" {
			parts = append(parts, hz)
		}
		rows = append(rows, strings.Join(parts, " · "))
	}
	return rows
}

// formatHz — частота из миллигерц: 60000 → «60 Hz», 59950 → «59.95 Hz».
func formatHz(mhz int64) string {
	if mhz <= 0 {
		return ""
	}
	s := strconv.FormatFloat(float64(mhz)/1000, 'f', 3, 64)
	s = strings.TrimRight(s, "0")
	s = strings.TrimSuffix(s, ".")
	return s + " Hz"
}

func battery() []string {
	dirs, err := filepath.Glob("/sys/class/power_supply/BAT*")
	if err != nil || len(dirs) == 0 {
		return nil
	}
	var rows []string
	for _, d := range dirs {
		var parts []string
		if cap := strings.TrimSpace(readFile(d + "/capacity")); cap != "" {
			parts = append(parts, cap+"%")
		}
		if st := strings.TrimSpace(readFile(d + "/status")); st != "" {
			parts = append(parts, st)
		}
		if tech := strings.TrimSpace(readFile(d + "/technology")); tech != "" {
			parts = append(parts, tech)
		}
		if len(parts) > 0 {
			rows = append(rows, strings.Join(parts, " · "))
		}
	}
	return rows
}

// ethNet — состояние проводных интерфейсов: «up <имя> <IPv4> <модель> …» —
// у любого есть носитель (linked), «down <имя> …» — ни у одного. Имя, адрес
// и модель чипа (pci.ids) каждого интерфейса; виртуальные (docker0, virbr0,
// br-*, lo) и Wi-Fi отсеиваются: у виртуальных нет каталога device в sysfs,
// у Wi-Fi нет каталога wireless. Словарь состояния рисует модель (netValue).
func ethNet() []string {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	var names []string
	up := false
	for _, i := range ifaces {
		if i.Flags&net.FlagLoopback != 0 {
			continue
		}
		if _, err := os.Stat("/sys/class/net/" + i.Name + "/device"); err != nil {
			continue
		}
		if _, err := os.Stat("/sys/class/net/" + i.Name + "/wireless"); err == nil {
			continue
		}
		entry := i.Name
		if ip := ipv4Of(i.Name); ip != "" {
			entry += " " + ip
		}
		if chip := netChip(i.Name); chip != "" {
			entry += " " + chip
		}
		names = append(names, entry)
		if i.Flags&net.FlagUp != 0 && i.Flags&net.FlagRunning != 0 {
			up = true
		}
	}
	if len(names) == 0 {
		return nil
	}
	state := "down"
	if up {
		state = "up"
	}
	return []string{state + " " + strings.Join(names, " · ")}
}

// netChip — чип сетевого интерфейса: vendor/device из sysfs → pci.ids.
func netChip(ifname string) string {
	base := "/sys/class/net/" + ifname + "/device"
	vendor := strings.TrimPrefix(strings.TrimSpace(readFile(base+"/vendor")), "0x")
	device := strings.TrimPrefix(strings.TrimSpace(readFile(base+"/device")), "0x")
	if vendor == "" || device == "" {
		return ""
	}
	return pciName(vendor, device)
}
