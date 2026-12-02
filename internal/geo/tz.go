// Package geo — где мы и где сервер, с точностью до страны. Только ради
// красоты карты: без сети, по тому, что уже лежит в системе.
package geo

import (
	"bufio"
	"io"
	"os"
	"strconv"
	"strings"
)

// Файлы tzdata — есть в любом Arch (пакет tzdata).
const (
	localtime = "/etc/localtime"
	zoneTab   = "/usr/share/zoneinfo/zone.tab"
	tzdataZi  = "/usr/share/zoneinfo/tzdata.zi"
)

// HomeCountry — страна по часовому поясу системы: код ISO 3166 («UA»).
// "" — пояс без страны (UTC) или не определить.
func HomeCountry() string {
	target, err := os.Readlink(localtime)
	if err != nil {
		return ""
	}
	zone := zoneName(target)
	if zone == "" {
		return ""
	}
	tab, err := os.Open(zoneTab)
	if err != nil {
		return ""
	}
	defer tab.Close()
	links := map[string]string{}
	if zi, err := os.Open(tzdataZi); err == nil {
		links = readLinks(zi)
		zi.Close()
	}
	return country(zone, readZoneTab(tab), links)
}

// country — страна пояса. Старое имя (Europe/Kiev) — по ссылке на новое,
// но только когда имени нет в таблице: ссылки склеивают и разные страны
// (Ljubljana → Belgrade).
func country(zone string, countries, links map[string]string) string {
	if c := countries[zone]; c != "" {
		return c
	}
	return countries[links[zone]]
}

// zoneName — имя пояса из пути, на который ссылается /etc/localtime:
// «/usr/share/zoneinfo/Europe/Kyiv», «../usr/share/zoneinfo/posix/Europe/Kyiv» → «Europe/Kyiv».
func zoneName(target string) string {
	const dir = "zoneinfo/"
	i := strings.LastIndex(target, dir)
	if i < 0 {
		return ""
	}
	zone := target[i+len(dir):]
	// posix/ и right/ — те же пояса в другом виде.
	for _, p := range []string{"posix/", "right/"} {
		zone = strings.TrimPrefix(zone, p)
	}
	return zone
}

// readZoneTab — пояс → страна из zone.tab: «UA	+5026+03031	Europe/Kyiv	…».
func readZoneTab(r io.Reader) map[string]string {
	m := map[string]string{}
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		line := sc.Text()
		if strings.HasPrefix(line, "#") {
			continue
		}
		f := strings.Split(line, "\t")
		if len(f) >= 3 {
			m[f[2]] = f[0]
		}
	}
	return m
}

// readLinks — старое имя → новое из tzdata.zi: «L Europe/Kyiv Europe/Kiev».
func readLinks(r io.Reader) map[string]string {
	m := map[string]string{}
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) == 3 && f[0] == "L" {
			m[f[2]] = f[1]
		}
	}
	return m
}

// HomeCity — координаты главного города часового пояса системы, в
// градусах (из zone.tab: Europe/Kyiv → Киев). Так карта открывается
// на своём городе без сети. ok false — пояс без города (UTC) или не
// определить.
func HomeCity() (lat, lon float64, ok bool) {
	target, err := os.Readlink(localtime)
	if err != nil {
		return 0, 0, false
	}
	zone := zoneName(target)
	tab, err := os.Open(zoneTab)
	if err != nil {
		return 0, 0, false
	}
	defer tab.Close()
	coords := readZoneCoords(tab)
	c, found := coords[zone]
	if !found {
		if zi, err := os.Open(tzdataZi); err == nil {
			c, found = coords[readLinks(zi)[zone]] // старое имя пояса
			zi.Close()
		}
	}
	if !found {
		return 0, 0, false
	}
	return parseISO6709(c)
}

// readZoneCoords — пояс → координаты из zone.tab: «+5026+03031».
func readZoneCoords(r io.Reader) map[string]string {
	m := map[string]string{}
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		f := strings.Split(sc.Text(), "\t")
		if len(f) >= 3 && !strings.HasPrefix(f[0], "#") {
			m[f[2]] = f[1]
		}
	}
	return m
}

// parseISO6709 — координаты zone.tab в градусах: «±DDMM±DDDMM» или
// «±DDMMSS±DDDMMSS».
func parseISO6709(s string) (lat, lon float64, ok bool) {
	split := strings.IndexAny(s[min(1, len(s)):], "+-") + 1
	if split <= 0 {
		return 0, 0, false
	}
	lat, ok1 := dms(s[:split], 2)
	lon, ok2 := dms(s[split:], 3)
	return lat, lon, ok1 && ok2
}

// dms — «±DDMM[SS]» (deg — сколько цифр у градусов) в градусах.
func dms(s string, deg int) (float64, bool) {
	if len(s) != 1+deg+2 && len(s) != 1+deg+4 || (s[0] != '+' && s[0] != '-') {
		return 0, false
	}
	parts := []string{s[1 : 1+deg], s[1+deg : 3+deg]}
	if len(s) == 1+deg+4 {
		parts = append(parts, s[3+deg:])
	}
	v, div := 0.0, 1.0
	for _, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil {
			return 0, false
		}
		v += float64(n) / div
		div *= 60
	}
	if s[0] == '-' {
		v = -v
	}
	return v, true
}
