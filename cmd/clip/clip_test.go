package main

import (
	"fmt"
	"os"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

const listOut = "12\thello world\n11\t[[ binary data 18 KiB png 996x95 ]]\n10\tgit checkout PKGBUILD\n9\tпривет мир\n"

func TestParseList(t *testing.T) {
	es := parseList([]byte(listOut))
	if len(es) != 4 {
		t.Fatalf("len = %d", len(es))
	}
	if e := es[1]; !e.Image || e.Preview != "png 996×95 · 18 KiB" || e.Mime != "image/png" || e.ID != "11" {
		t.Errorf("image = %+v", e)
	}
	if e := es[0]; e.Image || e.Preview != "hello world" || e.Mime != "" {
		t.Errorf("text = %+v", e)
	}
}

// testModel — четыре записи истории, «git checkout PKGBUILD» закреплена,
// в буфере — первая.
func testModel() model {
	m := newModel(state{Pins: []pin{{Text: "git checkout PKGBUILD", Preview: "git checkout PKGBUILD"}}}, nil)
	m.stateOK = false // тесты не пишут файл
	m.width, m.height = 60, 10
	m.hist, m.curID, m.cur = parseList([]byte(listOut)), "12", []byte("hello world\n")
	m.refilter()
	return m
}

func press(m model, keys ...tea.KeyPressMsg) model {
	for _, k := range keys {
		mm, _ := m.Update(k)
		m = mm.(model)
	}
	return m
}

var (
	altX  = tea.KeyPressMsg{Code: 'x', Mod: tea.ModAlt}
	altR  = tea.KeyPressMsg{Code: 'r', Mod: tea.ModAlt}
	down  = tea.KeyPressMsg{Code: tea.KeyDown}
	esc   = tea.KeyPressMsg{Code: tea.KeyEscape}
	enter = tea.KeyPressMsg{Code: tea.KeyEnter}
)

func TestRowsHidePinned(t *testing.T) {
	m := testModel()
	if m.npins != 1 || len(m.rows) != 4 { // 1 закреп + 3 записи (закреплённая в истории не повторяется)
		t.Fatalf("npins = %d, rows = %d", m.npins, len(m.rows))
	}
	if !m.isCurrent(m.rows[1]) || m.isCurrent(m.rows[0]) {
		t.Error("в буфере — первая запись истории")
	}
}

func TestSearchLayout(t *testing.T) {
	m := testModel()
	m = press(m, tea.KeyPressMsg{Code: 'g', Text: "g"}, tea.KeyPressMsg{Code: 'h', Text: "р"}) // «пр» в латинской раскладке — «gh»
	if len(m.rows) != 1 || m.rows[0].hist != 3 {
		t.Fatalf("rows = %+v", m.rows)
	}
}

func TestAsk(t *testing.T) {
	m := testModel()
	m = press(m, down, altX)
	if m.ask != askDelete {
		t.Fatal("alt+x — вопрос")
	}
	if m = press(m, altX); m.ask != askDelete {
		t.Error("повторное alt+x не меняет вопрос")
	}
	if m = press(m, esc); m.ask != askNone {
		t.Error("esc снимает вопрос")
	}
	if m = press(m, altR, down); m.ask != askNone || m.sel != 2 {
		t.Error("другая клавиша снимает вопрос и делает своё")
	}
	m = press(m, altX)
	if _, cmd := m.Update(enter); cmd == nil {
		t.Error("enter подтверждает")
	}
}

func TestDeletePin(t *testing.T) {
	m := testModel()
	m = press(m, altX)
	mm, cmd := m.Update(enter)
	m = mm.(model)
	if len(m.st.Pins) != 0 || cmd == nil {
		t.Errorf("закреп не удалён: %+v", m.st.Pins)
	}
}

// PREVIEW=1 go test ./cmd/clip -run Preview -v — кадры окна.
func TestPreview(t *testing.T) {
	if os.Getenv("PREVIEW") == "" {
		t.Skip()
	}
	m := testModel()
	show := func(m model) { fmt.Println(ansi.Strip(m.View().Content)) }
	show(m)
	show(press(m, down, down, altX))
	show(press(m, altR))
	show(press(m, tea.KeyPressMsg{Code: 'g', Text: "g"}))
	m.width = 30
	m.help = true
	fmt.Println(strings.Repeat("-", 30))
	show(m)
}

// Устаревший номер: та же запись ищется в свежем списке по превью и типу.
func TestFindSame(t *testing.T) {
	hist := parseList([]byte("5575\t[[ binary data 18 KiB png 506x226 ]]\n5574\tgit clone\n5570\tls\n"))
	if f, ok := findSame(hist, entry{ID: "5568", Preview: "git clone"}); !ok || f.ID != "5574" {
		t.Errorf("text: %+v %v", f, ok)
	}
	img := parseList([]byte("5568\t[[ binary data 18 KiB png 506x226 ]]\n"))[0]
	if f, ok := findSame(hist, img); !ok || f.ID != "5575" {
		t.Errorf("image: %+v %v", f, ok)
	}
	if _, ok := findSame(hist, entry{ID: "1", Preview: "gone"}); ok {
		t.Error("gone found")
	}
}
