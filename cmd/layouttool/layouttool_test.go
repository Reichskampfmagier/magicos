package main

import (
	"errors"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"magicos/internal/layouts"
)

const sampleXML = `<xkbConfigRegistry><layoutList>
<layout><configItem><name>us</name><shortDescription>en</shortDescription><description>English (US)</description></configItem>
<variantList><variant><configItem><name>dvorak</name><description>English (Dvorak)</description></configItem></variant></variantList></layout>
<layout><configItem><name>ru</name><shortDescription>ru</shortDescription><description>Russian</description></configItem>
<variantList><variant><configItem><name>phonetic</name><description>Russian (phonetic)</description></configItem></variant></variantList></layout>
<layout><configItem><name>eu</name><shortDescription>eu</shortDescription><description>EurKEY (US)</description></configItem></layout>
</layoutList></xkbConfigRegistry>`

func catalog(t *testing.T) []layout {
	t.Helper()
	cat, err := layouts.ParseCatalog([]byte(sampleXML))
	if err != nil {
		t.Fatal(err)
	}
	return cat
}

func TestCatalog(t *testing.T) {
	cat := catalog(t)
	if len(cat) != 5 {
		t.Fatalf("got %d layouts", len(cat))
	}
	dv := cat[1]
	if dv.ID() != "us(dvorak)" || dv.Label() != "En" || dv.Desc != "English (Dvorak)" {
		t.Errorf("variant: %+v", dv)
	}
	if l, ok := layouts.ByDesc(cat, "EurKEY (US)"); !ok || l.Layout != "eu" {
		t.Errorf("byDesc: %+v %v", l, ok)
	}
	if !dv.Matches("dvo en") || dv.Matches("russian") {
		t.Error("matches")
	}
}

func TestApplyCmds(t *testing.T) {
	cat := catalog(t)
	got := applyCmds([]layout{cat[0], cat[3]}, 1)
	want := []string{
		`input type:keyboard xkb_variant ""`,
		`input type:keyboard xkb_layout "us,ru"`,
		`input type:keyboard xkb_variant ",phonetic"`,
		`input type:keyboard xkb_switch_layout 1`,
	}
	if !slices.Equal(got, want) {
		t.Errorf("got %q", got)
	}
	// Без вариантов — вариант только сбрасывается.
	if got := applyCmds([]layout{cat[0], cat[2]}, 0); len(got) != 3 {
		t.Errorf("got %q", got)
	}
}

func TestLayoutConf(t *testing.T) {
	cat := catalog(t)
	names, vars := parseLayoutConf(layoutConf([]layout{cat[4], cat[3]}, false))
	if !slices.Equal(names, []string{"eu", "ru"}) || !slices.Equal(vars, []string{"", "phonetic"}) {
		t.Errorf("%q %q", names, vars)
	}
}

func TestSwayError(t *testing.T) {
	if e := swayError([]byte(`[{"success":false,"error":"Failed to compile keymap"}]`)); e != "Failed to compile keymap" {
		t.Errorf("%q", e)
	}
	if e := swayError([]byte(`[{"success":true}]`)); e != "" {
		t.Errorf("%q", e)
	}
}

func press(m model, keys ...string) (model, tea.Cmd) {
	var cmd tea.Cmd
	for _, k := range keys {
		var msg tea.KeyPressMsg
		switch k {
		case "enter":
			msg = tea.KeyPressMsg{Code: tea.KeyEnter}
		case "esc":
			msg = tea.KeyPressMsg{Code: tea.KeyEscape}
		case "up":
			msg = tea.KeyPressMsg{Code: tea.KeyUp}
		case "down":
			msg = tea.KeyPressMsg{Code: tea.KeyDown}
		case "left":
			msg = tea.KeyPressMsg{Code: tea.KeyLeft}
		case "right":
			msg = tea.KeyPressMsg{Code: tea.KeyRight}
		case "backspace":
			msg = tea.KeyPressMsg{Code: tea.KeyBackspace}
		default:
			r := []rune(k)[0]
			msg = tea.KeyPressMsg{Code: r, Text: k}
		}
		var tm tea.Model
		tm, cmd = m.Update(msg)
		m = tm.(model)
	}
	return m, cmd
}

func testModel(t *testing.T) model {
	cat := catalog(t)
	ls := []layout{cat[4], cat[2]} // eu, ru
	return newModel(cat, ls, swayKeyboard{Type: "keyboard", Names: []string{"EurKEY (US)", "Russian"}, Active: 1}, false, false, nil)
}

func TestStartsOnActive(t *testing.T) {
	m := testModel(t)
	if m.cursor != 1 || m.active != 1 {
		t.Errorf("cursor %d active %d", m.cursor, m.active)
	}
}

func TestRemoveAsks(t *testing.T) {
	m := testModel(t)
	m, _ = press(m, "x")
	if m.ask != 1 {
		t.Fatal("x must ask")
	}
	m, _ = press(m, "x") // повторное X ничего не делает
	if m.ask != 1 || len(m.ls) != 2 {
		t.Fatal("second x changed something")
	}
	m, _ = press(m, "esc")
	if m.ask != -1 || m.quit {
		t.Fatal("esc must only drop the question")
	}
	m, _ = press(m, "ч") // X на русской раскладке
	if m.ask != 1 {
		t.Fatal("russian x must ask")
	}
	m, _ = press(m, "down") // любая другая клавиша снимает вопрос
	if m.ask != -1 {
		t.Fatal("other key must drop the question")
	}
	m, _ = press(m, "x")
	m, cmd := press(m, "enter")
	if len(m.ls) != 1 || m.ls[0].Layout != "eu" || cmd == nil || !m.busy {
		t.Fatalf("enter must remove: %+v", m.ls)
	}
}

func TestLastCannotBeRemoved(t *testing.T) {
	m := testModel(t)
	m.ls = m.ls[:1]
	m.cursor = 0
	m, _ = press(m, "x")
	if m.ask != -1 {
		t.Error("last layout must not be removable")
	}
}

func TestReorder(t *testing.T) {
	m := testModel(t)
	var tm tea.Model
	tm, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyUp, Mod: tea.ModAlt})
	m = tm.(model)
	if m.ls[0].Layout != "ru" || m.cursor != 0 {
		t.Errorf("alt+up: %+v cursor %d", m.ls, m.cursor)
	}
}

func TestRadialToggle(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	m := testModel(t)
	// done — sway и systemd ответили (команду в тесте не выполняем).
	done := func(m model) model {
		tm, _ := m.Update(appliedMsg{kerr: errors.New("test")})
		return tm.(model)
	}
	m, _ = press(m, "up", "up", "up", "enter")
	if !m.radial || !loadFlag(RadialFile) {
		t.Error("enter on radial must turn it on and save")
	}
	m, _ = press(done(m), "left")
	if m.radial || loadFlag(RadialFile) {
		t.Error("← must turn it off")
	}
	m, _ = press(done(m), "left") // уже off — остаётся off
	if m.radial {
		t.Error("← twice must stay off")
	}
	m, _ = press(done(m), "right")
	if !m.radial || !loadFlag(RadialFile) {
		t.Error("→ must turn it on")
	}
}

// На круговом меню — не больше MaxRadial раскладок.
func TestRadialMax(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	cat := catalog(t)
	m := testModel(t)
	m.ls = cat[:5]
	m.cursor = rowRadial
	m, _ = press(m, "right")
	if m.radial {
		t.Error("radial must not turn on with 5 layouts")
	}
	m.ls, m.radial = cat[:4], true
	m.cursor = 0
	m, _ = press(m, "a")
	if m.add != nil {
		t.Error("a must not open the picker with 4 layouts and radial on")
	}
}

func TestWinSpace(t *testing.T) {
	if !strings.Contains(layoutConf(catalog(t)[:1], true), "bindsym --no-repeat --no-warn --to-code Mod4+space nop magicos-layoutmenu open\nbindsym --release Mod4+space nop magicos-layoutmenu release") {
		t.Error("radial on: win+space must open the menu")
	}
	if !strings.Contains(layoutConf(catalog(t)[:1], false), "xkb_switch_layout next") {
		t.Error("radial off: win+space must switch")
	}
}

func TestPicker(t *testing.T) {
	m := testModel(t)
	m, _ = press(m, "a", "d", "v")
	if m.add == nil || string(m.add.Query) != "dv" {
		t.Fatal("letters must go into the field")
	}
	if c := m.candidates(); len(c) != 1 || c[0].ID() != "us(dvorak)" {
		t.Fatalf("candidates %+v", c)
	}
	m, _ = press(m, "backspace") // в поле Backspace стирает знак
	if m.add == nil || string(m.add.Query) != "d" {
		t.Fatal("backspace must erase in the field")
	}
	m, cmd := press(m, "v", "enter")
	if m.add != nil || len(m.ls) != 3 || m.ls[2].ID() != "us(dvorak)" || cmd == nil {
		t.Fatalf("enter must add: %+v", m.ls)
	}
}

func TestRender(t *testing.T) {
	m := testModel(t)
	out := strings.Split(ansi.Strip(m.render()), "\n")
	want := []string{
		"  active layout:  ● Ru  Russian",
		"  radial menu      off   on ",
		"  in-field hint    off   on ",
		"─ available layouts ────────────────────────────────────",
		"  ○ Eu  EurKEY (US)",
		"› ● Ru  Russian                                         ",
		"  a add · x remove · alt+↑↓ order · q quit", // курсор на включённой — enter не нужен
	}
	for i, w := range want {
		if out[i] != w {
			t.Errorf("line %d:\n got %q\nwant %q", i, out[i], w)
		}
	}
}

// Данные меню: не больше MaxRadial, включённая — только если sway про тот же список.
func TestMenuData(t *testing.T) {
	cat := catalog(t)
	d := newMenuData(cat[:5], swayKeyboard{Names: make([]string, 5), Active: 4})
	if len(d.Layouts) != MaxRadial || d.Active != -1 || d.Layouts[1].Label != "En" {
		t.Errorf("%+v", d)
	}
	d = newMenuData(cat[:2], swayKeyboard{Names: make([]string, 2), Active: 1})
	if d.Active != 1 || d.Layouts[1].Desc != "English (Dvorak)" {
		t.Errorf("%+v", d)
	}
}

// in-field hint: ←→ и Enter, как radial menu; сохраняется в файл.
func TestInfieldToggle(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	m := testModel(t)
	m, _ = press(m, "up", "up", "right")
	if !m.infield || !loadFlag(InfieldFile) || m.radial {
		t.Error("→ on in-field hint must turn it on")
	}
	m, _ = press(m, "enter")
	if m.infield || loadFlag(InfieldFile) {
		t.Error("enter must turn it off")
	}
}

func TestHintText(t *testing.T) {
	cases := map[string]string{"show Ru 1": "● Ru", "show En 0": "○ En", "hide": ""}
	for in, want := range cases {
		if got, _, ok := hintText(in); !ok || got != want {
			t.Errorf("%q → %q", in, got)
		}
	}
	if _, _, ok := hintText("show Ru"); ok {
		t.Error("bad command accepted")
	}
}
