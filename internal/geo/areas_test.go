package geo

import "testing"

func TestAreas(t *testing.T) {
	as := Areas()
	countries, regions := 0, map[string][]Area{}
	for _, a := range as {
		if a.Region {
			regions[a.Country] = append(regions[a.Country], a)
		} else {
			countries++
		}
	}
	if countries < 200 || len(regions["UA"]) < 25 {
		t.Fatalf("%d countries, %d regions of Ukraine", countries, len(regions["UA"]))
	}
	// Взгляд Украины: Крым и Севастополь — регионы Украины.
	for _, want := range []string{"Autonomous Republic of Crimea", "Sevastopol", "Kyiv", "Lviv"} {
		found := false
		for _, a := range regions["UA"] {
			found = found || a.Name() == want
		}
		if !found {
			t.Errorf("no %s among regions of Ukraine", want)
		}
	}
	for _, a := range regions["RU"] {
		if a.Name() == "Sevastopol" || a.Name() == "Autonomous Republic of Crimea" {
			t.Errorf("%s under RU", a.Name())
		}
	}
}

// Поиск — по любому имени, без регистра: по-английски, по-русски, по-украински.
func TestAreaMatch(t *testing.T) {
	var lviv Area
	for _, a := range Areas() {
		if a.Region && a.Country == "UA" && a.Name() == "Lviv" {
			lviv = a
		}
	}
	for q, want := range map[string]bool{"lviv": true, "ЛЬВОВ": true, "львів": true, "": true, "kyiv": false} {
		if lviv.Match(q) != want {
			t.Errorf("%q: %v", q, !want)
		}
	}
	lon0, lat0, lon1, lat1 := lviv.Box()
	if lon0 < 22 || lon1 > 26 || lat0 < 48 || lat1 > 51 || lon0 >= lon1 {
		t.Errorf("Lviv box %v %v %v %v", lon0, lat0, lon1, lat1)
	}
}
