package geo

import "testing"

// inside — точка внутри страны (ненулевое правило: дыры учитываются).
func inside(c Country, lon, lat float32) bool {
	w := 0
	for _, r := range c.Rings {
		for i := range r {
			a, b := r[i], r[(i+1)%len(r)]
			cross := (b.Lon-a.Lon)*(lat-a.Lat) - (lon-a.Lon)*(b.Lat-a.Lat)
			switch {
			case a.Lat <= lat && b.Lat > lat && cross > 0:
				w++
			case a.Lat > lat && b.Lat <= lat && cross < 0:
				w--
			}
		}
	}
	return w != 0
}

func where(lon, lat float32) []string {
	var codes []string
	for _, c := range Countries() {
		if inside(c, lon, lat) {
			codes = append(codes, c.Code)
		}
	}
	return codes
}

func TestCountries(t *testing.T) {
	cs := Countries()
	if len(cs) < 240 {
		t.Fatalf("%d countries", len(cs))
	}
	have := map[string]bool{}
	for _, c := range cs {
		have[c.Code] = true
		for _, r := range c.Rings {
			if len(r) < 3 {
				t.Errorf("%s: ring of %d points", c.Code, len(r))
			}
		}
	}
	// Мелкие страны, где бывают серверы VPN, не пропали при упрощении.
	for _, code := range []string{"UA", "NL", "FR", "NO", "LU", "SG", "MC", "LI", "AD", "MT", "HK", "VA"} {
		if !have[code] {
			t.Errorf("no %s", code)
		}
	}
}

// Границы — с точки зрения Украины.
func TestBorders(t *testing.T) {
	for _, tc := range []struct {
		name     string
		lon, lat float32
		want     string
	}{
		{"Simferopol", 34.1, 44.95, "UA"},
		{"Sevastopol", 33.52, 44.6, "UA"},
		{"Donetsk", 37.8, 48.0, "UA"},
		{"Kyiv", 30.52, 50.45, "UA"},
		{"Amsterdam", 4.9, 52.37, "NL"},
		{"Maseru", 27.48, -29.31, "LS"}, // Лесото — дыра в ЮАР, не ЮАР
		{"Johannesburg", 28.05, -26.2, "ZA"},
	} {
		got := where(tc.lon, tc.lat)
		if len(got) != 1 || got[0] != tc.want {
			t.Errorf("%s: %v, want [%s]", tc.name, got, tc.want)
		}
	}
}
