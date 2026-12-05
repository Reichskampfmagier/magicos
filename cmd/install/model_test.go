package main

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"magicos/internal/theme"
)

func press(m model, k string) model {
	var msg tea.KeyPressMsg
	switch k {
	case "enter":
		msg = tea.KeyPressMsg{Code: tea.KeyEnter}
	case "esc":
		msg = tea.KeyPressMsg{Code: tea.KeyEscape}
	case "tab":
		msg = tea.KeyPressMsg{Code: tea.KeyTab}
	case "up":
		msg = tea.KeyPressMsg{Code: tea.KeyUp}
	case "down":
		msg = tea.KeyPressMsg{Code: tea.KeyDown}
	default:
		r := []rune(k)[0]
		msg = tea.KeyPressMsg{Code: r, Text: k}
	}
	mm, _ := m.Update(msg)
	return mm.(model)
}

func frame(m model) string { return ansi.Strip(m.render()) }

// Цвета пунктов: выше курсора и не настроен — оранжевый; под курсором и
// ниже — серый (ниже ещё и тусклый), даже если курсор там уже бывал;
// настроен — зелёный.
func TestItemStates(t *testing.T) {
	m := newModel()
	if s := m.state(itemNetwork); s != theme.Inactive {
		t.Fatalf("fresh network: state %d, want inactive", s)
	}
	if !m.untouched(itemDisk) || m.untouched(itemNetwork) {
		t.Error("fresh: disk must be dim, network (under cursor) not")
	}
	for _, i := range []item{itemKeyboard, itemHostname} {
		if s := m.state(i); s != theme.Inactive || !m.untouched(i) {
			t.Errorf("%s with default, not seen: state %d, want dim inactive", itemNames[i], s)
		}
	}
	m = press(m, "down") // на keyboard: под курсором ещё серый
	if s := m.state(itemKeyboard); s != theme.Inactive {
		t.Errorf("keyboard under cursor first time: state %d, want inactive", s)
	}
	m = press(m, "down")
	if s := m.state(itemKeyboard); s != theme.Active {
		t.Errorf("keyboard passed: state %d, want active", s)
	}
	m = press(m, "down")
	m = press(m, "down") // на disk
	for _, i := range []item{itemNetwork, itemUser} {
		if s := m.state(i); s != theme.Paused {
			t.Errorf("skipped %s: state %d, want paused", itemNames[i], s)
		}
	}
	m = press(m, "up")
	m = press(m, "up") // курсор на hostname: user и disk ниже — снова серые
	for _, i := range []item{itemUser, itemDisk} {
		if s := m.state(i); s != theme.Inactive || !m.untouched(i) {
			t.Errorf("%s below cursor: state %d, want dim inactive", itemNames[i], s)
		}
	}
	if s := m.state(itemNetwork); s != theme.Paused {
		t.Errorf("network above cursor: state %d, want paused", s)
	}
	m = press(m, "down") // с hostname на user
	m = press(m, "enter")
	if !m.inside {
		t.Fatal("enter did not open the item")
	}
	m = press(m, "f") // заглушка: настроено
	if s := m.state(itemUser); s != theme.Active {
		t.Errorf("done user: state %d, want active", s)
	}
	if m.inside || m.cursor != itemDisk {
		t.Errorf("after done: inside %v, cursor %s, want left, disk", m.inside, itemNames[m.cursor])
	}
}

// network настроен, когда есть провод с адресом; без него — снова нет.
func TestNetworkCable(t *testing.T) {
	m := newModel()
	m = update(m, wiredMsg{link{"enp3s0", "192.0.2.7"}, true})
	if !m.done[itemNetwork] || m.value[itemNetwork] != "cable · enp3s0" {
		t.Fatalf("cable: done %v, value %q", m.done[itemNetwork], m.value[itemNetwork])
	}
	m = press(m, "down")
	if s := m.state(itemNetwork); s != theme.Active {
		t.Errorf("network with cable, passed: state %d, want active", s)
	}
	m = update(m, wiredMsg{})
	if m.done[itemNetwork] {
		t.Error("cable unplugged, network still done")
	}
}

// Без iwd Enter на network показывает, почему Wi-Fi нет, Esc — обратно.
func TestNetworkNoWifi(t *testing.T) {
	m := newModel()
	m.wifiErr = "no iwd"
	m.width, m.height = 120, 40
	m = press(m, "enter")
	if !strings.Contains(frame(m), "wi-fi unavailable: no iwd") {
		t.Errorf("no reason on screen:\n%s", frame(m))
	}
	if m = press(m, "esc"); m.inside {
		t.Fatal("esc did not leave network")
	}
}

func update(m model, msg tea.Msg) model {
	mm, _ := m.Update(msg)
	return mm.(model)
}

// install: курсор встаёт на него, только когда всё обязательное задано;
// F ставит вопрос, его подтверждает Enter, снимает любая другая клавиша;
// повторное F ничего не меняет.
func TestInstallAsk(t *testing.T) {
	m := newModel()
	for range itemInstall {
		m = press(m, "down")
	}
	if m.cursor != itemDisk {
		t.Fatalf("cursor went to %s before everything is set", itemNames[m.cursor])
	}
	if m = press(m, "f"); m.ask {
		t.Fatal("install? asked before everything is set")
	}
	if !strings.Contains(frame(m), "network, user, disk first") {
		t.Errorf("no hint about what is missing:\n%s", frame(m))
	}
	m = update(m, wiredMsg{link{"enp3s0", "192.0.2.7"}, true})
	m.done[itemUser], m.done[itemDisk] = true, true
	if m = press(m, "down"); m.cursor != itemInstall {
		t.Fatal("cursor did not reach install when everything is set")
	}
	if m = press(m, "f"); !m.ask {
		t.Fatal("f did not ask install?")
	}
	if !strings.Contains(frame(m), "install?") {
		t.Errorf("no install? on screen:\n%s", frame(m))
	}
	if m = press(m, "f"); !m.ask {
		t.Fatal("second f changed the question")
	}
	if m = press(m, "x"); m.ask {
		t.Fatal("other key did not clear install?")
	}
	m = press(m, "f")
	if m = press(m, "esc"); m.ask {
		t.Fatal("esc did not clear install?")
	}
	if m = press(m, "enter"); m.ask {
		t.Fatal("enter without question asked install?")
	}
}

// Справа — содержимое пункта под курсором; Esc возвращает влево.
func TestRightPane(t *testing.T) {
	m := newModel()
	m.width, m.height = 100, 40
	m = press(m, "down")
	if !strings.Contains(frame(m), "keyboard layouts") {
		t.Fatalf("right pane does not follow cursor:\n%s", frame(m))
	}
	m = press(m, "enter")
	if m = press(m, "esc"); m.inside {
		t.Fatal("esc did not leave the item")
	}
}

// Логотип знаками — под размер экрана: клетками или словом.
func TestLogoChars(t *testing.T) {
	st := theme.New(true)
	for _, c := range []struct{ w, h, rows int }{{200, 60, logoRows}, {30, 60, 1}, {200, 3, 1}} {
		l := logoChars(st, c.w, c.h)
		if len(l) != c.rows {
			t.Errorf("%dx%d: %d rows, want %d", c.w, c.h, len(l), c.rows)
		}
		for _, r := range l {
			if w := ansi.StringWidth(r); w > c.w {
				t.Errorf("%dx%d: row %d wide", c.w, c.h, w)
			}
		}
	}
}

// Логотип картинкой: влезает в отведённое место, буквы и тень на месте.
func TestLogoImage(t *testing.T) {
	m := newModel()
	m.cw, m.ch = 10, 20
	for _, room := range [][2]int{{196, 40}, {76, 8}, {200, 3}} {
		cols, rows, ok := m.logoBox(room[0], room[1])
		if !ok {
			t.Fatalf("%v: no room for picture", room)
		}
		if cols > room[0] || rows > room[1] {
			t.Errorf("%v: picture %dx%d does not fit", room, cols, rows)
		}
	}
	img := drawLogo(m.st, 600, 120)
	ink, shadow := 0, 0
	for i := 0; i < len(img.Pix); i += 4 {
		if img.Pix[i+3] == 255 { // на чёрном фоне подложка (Shade) — тёмная, буквы — яркие
			if bright := max(img.Pix[i], img.Pix[i+1], img.Pix[i+2]); bright < 128 {
				shadow++
			} else {
				ink++
			}
		}
	}
	if ink < 1000 || shadow < 100 {
		t.Errorf("logo: %d ink pixels, %d shadow pixels", ink, shadow)
	}
}

// Кадр — ровно в экран, на любом размере.
func TestFrameFits(t *testing.T) {
	for _, size := range [][2]int{{200, 60}, {100, 30}, {60, 20}} {
		m := newModel()
		m.width, m.height = size[0], size[1]
		f := strings.Split(frame(m), "\n")
		if len(f) != size[1] {
			t.Errorf("%dx%d: frame has %d rows", size[0], size[1], len(f))
		}
		for _, r := range f {
			if w := ansi.StringWidth(r); w > size[0] {
				t.Errorf("%dx%d: row %d wide", size[0], size[1], w)
			}
		}
	}
}
