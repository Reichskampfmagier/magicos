package layouts

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"magicos/internal/theme"
)

const sampleXML = `<xkbConfigRegistry><layoutList>
<layout><configItem><name>us</name><shortDescription>en</shortDescription><description>English (US)</description></configItem>
<variantList><variant><configItem><name>dvorak</name><description>English (Dvorak)</description></configItem></variant></variantList></layout>
<layout><configItem><name>ru</name><shortDescription>ru</shortDescription><description>Russian</description></configItem></layout>
</layoutList></xkbConfigRegistry>`

func TestCatalog(t *testing.T) {
	cat, err := ParseCatalog([]byte(sampleXML))
	if err != nil || len(cat) != 3 {
		t.Fatalf("catalog %+v, %v", cat, err)
	}
	if dv := cat[1]; dv.ID() != "us(dvorak)" || dv.Label() != "En" || !dv.Matches("dvo en") || dv.Matches("russian") {
		t.Errorf("dvorak %+v", dv)
	}
	if l, ok := ByID(cat, "ru", ""); !ok || l.Desc != "Russian" {
		t.Errorf("ByID ru: %+v %v", l, ok)
	}
}

func key(k string) tea.KeyPressMsg {
	switch k {
	case "enter":
		return tea.KeyPressMsg{Code: tea.KeyEnter}
	case "esc":
		return tea.KeyPressMsg{Code: tea.KeyEscape}
	case "down":
		return tea.KeyPressMsg{Code: tea.KeyDown}
	}
	return tea.KeyPressMsg{Code: []rune(k)[0], Text: k}
}

// Поиск: буквы — в поле, уже выбранных нет в найденном, Enter — выбор,
// Esc — закрыть без выбора.
func TestPicker(t *testing.T) {
	cat, _ := ParseCatalog([]byte(sampleXML))
	have := []Layout{cat[0]}
	p := NewPicker(time.Now())
	if c := p.Candidates(cat, have); len(c) != 2 {
		t.Fatalf("candidates without query: %+v", c)
	}
	for _, r := range "en" {
		p.Key(key(string(r)), string(r), p.Candidates(cat, have))
	}
	found := p.Candidates(cat, have)
	if string(p.Query) != "en" || len(found) != 1 || found[0].ID() != "us(dvorak)" {
		t.Fatalf("query %q found %+v", string(p.Query), found)
	}
	if out := ansi.Strip(strings.Join(p.Lines(theme.New(true), time.Now(), 50, found), "\n")); !strings.Contains(out, "English (Dvorak)") {
		t.Errorf("lines:\n%s", out)
	}
	l, picked, done := p.Key(key("enter"), "enter", found)
	if !picked || !done || l.ID() != "us(dvorak)" {
		t.Errorf("enter: %+v %v %v", l, picked, done)
	}
	if _, picked, done := NewPicker(time.Now()).Key(key("esc"), "esc", found); picked || !done {
		t.Error("esc must close without a pick")
	}
}
