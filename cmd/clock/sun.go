package main

import (
	"bufio"
	"math"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Световой день на шкале суток: от восхода до заката. Место на Земле —
// из часового пояса системы: в таблице поясов (zone1970.tab) у каждого
// пояса есть координаты его главного города (у Europe/Kyiv — Киев).
// Своих настроек места нет: пояс и так задан в системе.

// zoneTables — где искать координаты поясов.
var zoneTables = []string{"/usr/share/zoneinfo/zone1970.tab", "/usr/share/zoneinfo/zone.tab"}

// geo — широта и долгота в градусах (север и восток — плюс).
type geo struct{ lat, lon float64 }

// zonePlace — координаты часового пояса системы; false — не нашлись
// (пояс UTC или таблицы нет).
var zonePlace = sync.OnceValues(func() (geo, bool) { return lookupPlace(tzName(), zoneTables) })

// lookupPlace ищет пояс name в таблицах поясов.
func lookupPlace(name string, tables []string) (geo, bool) {
	for _, path := range tables {
		f, err := os.Open(path)
		if err != nil {
			continue
		}
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			fields := strings.Split(sc.Text(), "\t")
			if len(fields) < 3 || strings.HasPrefix(fields[0], "#") || fields[2] != name {
				continue
			}
			f.Close()
			return parseCoords(fields[1])
		}
		f.Close()
	}
	return geo{}, false
}

// parseCoords разбирает координаты из таблицы поясов: «+5026+03031» —
// ±ГГММ±ГГГММ, бывает и с секундами: ±ГГММСС±ГГГММСС.
func parseCoords(s string) (geo, bool) {
	i := strings.LastIndexAny(s, "+-")
	if i <= 0 {
		return geo{}, false
	}
	lat, ok1 := parseDeg(s[:i], 2)
	lon, ok2 := parseDeg(s[i:], 3)
	return geo{lat, lon}, ok1 && ok2
}

// parseDeg — «+5026» → 50,43: знак, градусы (deg цифр), минуты, секунды.
func parseDeg(s string, deg int) (float64, bool) {
	if len(s) < 1+deg+2 {
		return 0, false
	}
	sign := 1.0
	if s[0] == '-' {
		sign = -1
	}
	s = s[1:]
	parts := []string{s[:deg], s[deg : deg+2]}
	if len(s) >= deg+4 {
		parts = append(parts, s[deg+2:deg+4])
	}
	v := 0.0
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil {
			return 0, false
		}
		v += float64(n) / math.Pow(60, float64(i))
	}
	return sign * v, true
}

// sunTimes — восход и заход солнца в день day (по его часовому поясу) в
// месте p. Формулы NOAA: склонение солнца и уравнение времени по дню
// года, край диска с поправкой на преломление (90,833°). up — false, если
// солнце в этот день не восходит или не заходит (полярные ночь и день).
func sunTimes(day time.Time, p geo) (rise, set time.Time, up bool) {
	y, mo, d := day.Date()
	noon := time.Date(y, mo, d, 12, 0, 0, 0, day.Location())
	g := 2 * math.Pi / 365 * float64(noon.YearDay()-1)
	eqTime := 229.18 * (0.000075 + 0.001868*math.Cos(g) - 0.032077*math.Sin(g) -
		0.014615*math.Cos(2*g) - 0.040849*math.Sin(2*g)) // минуты
	decl := 0.006918 - 0.399912*math.Cos(g) + 0.070257*math.Sin(g) - 0.006758*math.Cos(2*g) +
		0.000907*math.Sin(2*g) - 0.002697*math.Cos(3*g) + 0.00148*math.Sin(3*g) // радианы
	lat := p.lat * math.Pi / 180
	cosH := math.Cos(90.833*math.Pi/180)/(math.Cos(lat)*math.Cos(decl)) - math.Tan(lat)*math.Tan(decl)
	if cosH < -1 || cosH > 1 {
		return time.Time{}, time.Time{}, false
	}
	ha := math.Acos(cosH) * 180 / math.Pi
	utc := time.Date(y, mo, d, 0, 0, 0, 0, time.UTC)
	at := func(min float64) time.Time {
		return utc.Add(time.Duration(min * float64(time.Minute))).In(day.Location())
	}
	return at(720 - 4*(p.lon+ha) - eqTime), at(720 - 4*(p.lon-ha) - eqTime), true
}

// dayCells — где на шкале суток световой день сегодня: знаки от indent
// при k знаках на час. Пусто, если он выключен или место неизвестно.
func (m model) dayCells(k, indent int) map[int]bool {
	cells := map[int]bool{}
	p, ok := zonePlace()
	if !m.daylight || !ok {
		return cells
	}
	rise, set, up := sunTimes(m.now, p)
	if !up {
		return cells
	}
	pos := func(t time.Time) int { return (t.Hour()*60 + t.Minute()) * k / 60 }
	for i := pos(rise); i < pos(set); i++ {
		cells[indent+i] = true
	}
	return cells
}
