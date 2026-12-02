package geo

import (
	"strings"
	"testing"
)

func TestZoneName(t *testing.T) {
	for target, want := range map[string]string{
		"/usr/share/zoneinfo/Europe/Kyiv":         "Europe/Kyiv",
		"../usr/share/zoneinfo/America/Sao_Paulo": "America/Sao_Paulo",
		"/usr/share/zoneinfo/posix/Europe/Berlin": "Europe/Berlin",
		"/usr/share/zoneinfo/UTC":                 "UTC",
		"/somewhere/else":                         "",
	} {
		if got := zoneName(target); got != want {
			t.Errorf("zoneName(%q) = %q, want %q", target, got, want)
		}
	}
}

const tab = `# comment
UA	+5026+03031	Europe/Kyiv	most of Ukraine
SI	+4603+01431	Europe/Ljubljana
RS	+4450+02030	Europe/Belgrade
`

const zi = `R x 1 2 - 3
L Europe/Kyiv Europe/Kiev
L Europe/Belgrade Europe/Ljubljana
L Etc/UTC UTC
`

func TestCountry(t *testing.T) {
	countries := readZoneTab(strings.NewReader(tab))
	links := readLinks(strings.NewReader(zi))
	for zone, want := range map[string]string{
		"Europe/Kyiv":      "UA",
		"Europe/Kiev":      "UA", // старое имя — по ссылке
		"Europe/Ljubljana": "SI", // своё имя в таблице важнее ссылки на Belgrade
		"UTC":              "",
	} {
		if got := country(zone, countries, links); got != want {
			t.Errorf("%s: %q, want %q", zone, got, want)
		}
	}
}

// На этой машине — настоящий пояс: просто не падает и даёт код из двух букв или пусто.
func TestHomeCountry(t *testing.T) {
	if c := HomeCountry(); c != "" && len(c) != 2 {
		t.Errorf("HomeCountry() = %q", c)
	}
}

func TestParseISO6709(t *testing.T) {
	near := func(a, b float64) bool { return a-b < 1e-6 && b-a < 1e-6 }
	for _, c := range []struct {
		in       string
		lat, lon float64
		ok       bool
	}{
		{"+5026+03031", 50 + 26.0/60, 30 + 31.0/60, true},                               // Europe/Kyiv
		{"-3352+15113", -(33 + 52.0/60), 151 + 13.0/60, true},                           // Australia/Sydney
		{"+404251-0740023", 40 + 42.0/60 + 51.0/3600, -(74 + 0.0/60 + 23.0/3600), true}, // America/New_York
		{"+5026", 0, 0, false},
		{"5026+03031", 0, 0, false},
		{"", 0, 0, false},
	} {
		lat, lon, ok := parseISO6709(c.in)
		if ok != c.ok || ok && (!near(lat, c.lat) || !near(lon, c.lon)) {
			t.Errorf("%q: %v %v %v", c.in, lat, lon, ok)
		}
	}
}

func TestHomeCity(t *testing.T) {
	lat, lon, ok := HomeCity()
	t.Logf("home city: %.4f %.4f %v", lat, lon, ok)
	if ok && (lat < -90 || lat > 90 || lon < -180 || lon > 180) {
		t.Errorf("out of range: %v %v", lat, lon)
	}
}
