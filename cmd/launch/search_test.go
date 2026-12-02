package main

import (
	"slices"
	"testing"
)

func names(apps []app, idx []int) []string {
	var out []string
	for _, i := range idx {
		out = append(out, apps[i].Name)
	}
	return out
}

var searchApps = []app{
	{Name: "Firefox", Search: []string{"Firefox", "Web Browser", "Веб-браузер"}},
	{Name: "Kate", Search: []string{"KDE"}},
	{Name: "LibreOffice Writer", Search: []string{"Word Processor"}},
	{Name: "Telegram"},
	{Name: "Телеграм"},
	{Name: "Thunderbird", Search: []string{"Mail", "firefox-like"}},
}

func TestSearchLayouts(t *testing.T) {
	cases := map[string]string{
		"fire":     "Firefox",
		"ашку":     "Firefox", // fire в русской раскладке
		"ашкуащч":  "Firefox",
		"ntktuhfv": "Телеграм", // телеграм в английской раскладке
		"еудупкфь": "Telegram",
		"браузер":  "Firefox", // GenericName[ru]
		"lib wri":  "LibreOffice Writer",
		"writer":   "LibreOffice Writer",
		"low":      "LibreOffice Writer", // первые буквы слов
		"офис":     "",                   // русского имени у LibreOffice нет
	}
	for q, want := range cases {
		got := names(searchApps, search(searchApps, q, nil))
		if want == "" {
			if len(got) != 0 {
				t.Errorf("%q: %q, want nothing", q, got)
			}
			continue
		}
		if len(got) == 0 || got[0] != want {
			t.Errorf("%q: %q, want %q first", q, got, want)
		}
	}
}

// Совпадение в имени сильнее, чем в ключевых словах; начало имени —
// сильнее куска.
func TestSearchOrder(t *testing.T) {
	got := names(searchApps, search(searchApps, "fire", nil))
	if !slices.Equal(got, []string{"Firefox", "Thunderbird"}) {
		t.Errorf("fire: %q", got)
	}
}

func TestSearchEmpty(t *testing.T) {
	if got := search(searchApps, "  ", nil); len(got) != len(searchApps) {
		t.Errorf("empty query: %v", got)
	}
}

func TestWords(t *testing.T) {
	if got := words("LibreOffice Writer"); !slices.Equal(got, []string{"libre", "office", "writer"}) {
		t.Errorf("words = %q", got)
	}
	if got := words("Веб-браузер GNOME"); !slices.Equal(got, []string{"веб", "браузер", "gnome"}) {
		t.Errorf("words = %q", got)
	}
}

// Частота запусков поднимает приложение среди равных совпадений, но не
// выше более сильного совпадения и не в списке без запроса.
func TestSearchFrecency(t *testing.T) {
	apps := []app{{ID: "a", Name: "Foo Alpha"}, {ID: "b", Name: "Foo Beta"}, {ID: "c", Name: "Bar Foo"}}
	rank := func(id string) float64 { return map[string]float64{"b": 5, "c": 50}[id] }
	if got := names(apps, search(apps, "foo", rank)); !slices.Equal(got, []string{"Foo Beta", "Foo Alpha", "Bar Foo"}) {
		t.Errorf("foo: %q", got)
	}
	if got := names(apps, search(apps, "", rank)); !slices.Equal(got, []string{"Foo Alpha", "Foo Beta", "Bar Foo"}) {
		t.Errorf("empty query must keep the list order: %q", got)
	}
}
