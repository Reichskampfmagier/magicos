package main

import (
	"image/color"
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
	case "backspace":
		msg = tea.KeyPressMsg{Code: tea.KeyBackspace}
	case "left":
		msg = tea.KeyPressMsg{Code: tea.KeyLeft}
	case "right":
		msg = tea.KeyPressMsg{Code: tea.KeyRight}
	case "alt+up":
		msg = tea.KeyPressMsg{Code: tea.KeyUp, Mod: tea.ModAlt}
	case "shift+right":
		msg = tea.KeyPressMsg{Code: tea.KeyRight, Mod: tea.ModShift}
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
	if s := m.state(itemUser); s != theme.Paused {
		t.Errorf("inside user: state %d, want orange (paused)", s)
	}
	m = fillUser(m, "alex", "secret", "secret")
	if m = press(press(m, "esc"), "down"); m.inside || m.cursor != itemDisk {
		t.Errorf("after done: inside %v, cursor %s, want left, disk", m.inside, itemNames[m.cursor])
	}
	if s := m.state(itemUser); s != theme.Active {
		t.Errorf("done user, left: state %d, want active", s)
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

// typeIn набирает текст по букве.
func typeIn(m model, text string) model {
	for _, r := range text {
		mm, _ := m.Update(tea.KeyPressMsg{Code: r, Text: string(r)})
		m = mm.(model)
	}
	return m
}

// fillUser заполняет открытую форму user по шагам и сохраняет её; шаг с
// ошибкой дальше не пускает — там и останавливается.
func fillUser(m model, name, pass, repeat string) model {
	for _, t := range []string{name, pass, repeat} {
		m = press(typeIn(m, t), "enter")
		if m.user.err != "" || !m.inside {
			break
		}
	}
	return m
}

// Форма user: проверки имени и пароля, буквы — просто буквы, Esc
// оставляет набранное, выход затирает пароль.
func TestUserForm(t *testing.T) {
	open := func() model {
		m := newModel()
		m.width, m.height = 120, 40
		m.cursor = itemUser
		return press(m, "enter")
	}
	// Ошибка — у того шага, где она есть: Enter дальше не пускает.
	for _, c := range []struct {
		name, pass, repeat, err string
		at                      userField
	}{
		{"", "", "", "name is empty", fieldName},
		{"Alex", "", "", "name: a-z", fieldName},
		{"1alex", "", "", "name: a-z", fieldName},
		{"root", "", "", "taken by the system", fieldName},
		{"systemd-foo", "", "", "taken by the system", fieldName},
		{"alex", "", "", "password is empty", fieldPass},
		{"alex", "abc", "abd", "passwords do not match", fieldRepeat},
	} {
		m := fillUser(open(), c.name, c.pass, c.repeat)
		if m.done[itemUser] || !strings.Contains(m.user.err, c.err) || m.user.sel != c.at {
			t.Errorf("%q/%q/%q: done %v, err %q at %d, want %q at %d", c.name, c.pass, c.repeat,
				m.done[itemUser], m.user.err, m.user.sel, c.err, c.at)
		}
		if !strings.Contains(frame(m), c.err) {
			t.Errorf("%q: error not on screen", c.name)
		}
	}

	// Esc — шаг назад, набранное остаётся; Backspace в пустом поле — тоже
	// шаг назад; с первого шага — к пунктам.
	m := press(typeIn(open(), "alex"), "enter")
	m = typeIn(m, "pw")
	m = press(m, "esc")
	if m.user.sel != fieldName || !m.inside || m.user.name() != "alex" || string(m.user.text[fieldPass]) != "pw" {
		t.Fatalf("esc on password: sel %d, inside %v", m.user.sel, m.inside)
	}
	m = press(press(m, "enter"), "enter") // → repeat
	m = press(m, "backspace")             // пусто — назад
	if m.user.sel != fieldPass {
		t.Fatalf("backspace in empty repeat: sel %d", m.user.sel)
	}
	m = press(m, "backspace") // не пусто — стирает знак
	if m.user.sel != fieldPass || string(m.user.text[fieldPass]) != "p" {
		t.Fatalf("backspace in password: sel %d, %q", m.user.sel, string(m.user.text[fieldPass]))
	}
	m = press(press(m, "up"), "down") // стрелки шаги не меняют
	if m.user.sel != fieldPass {
		t.Fatalf("arrows moved the step: %d", m.user.sel)
	}
	m = press(press(m, "esc"), "esc")
	if m.inside {
		t.Fatal("esc on name: still inside")
	}

	m = typeIn(open(), "qhxq") // буквы-команды — просто буквы
	if got := m.user.name(); got != "qhxq" || !m.inside {
		t.Fatalf("typed qhxq: name %q, inside %v", got, m.inside)
	}
	m = press(m, "backspace")
	if got := m.user.name(); got != "qhx" {
		t.Errorf("backspace: name %q, want qhx", got)
	}
	m = press(m, "esc")
	if m.inside || m.user.name() != "qhx" {
		t.Errorf("esc: inside %v, name %q, want left and kept", m.inside, m.user.name())
	}

	m = fillUser(open(), "alex", "s3cret", "s3cret")
	if !m.done[itemUser] || m.value[itemUser] != "alex" || !m.inside || m.user.name() != "" || m.user.sel != fieldName {
		t.Fatalf("saved: done %v, value %q, inside %v, form %q at %d", m.done[itemUser], m.value[itemUser],
			m.inside, m.user.name(), m.user.sel)
	}
	if f := frame(m); strings.Contains(f, "s3cret") || !strings.Contains(f, "alex") || !strings.Contains(f, "admin") {
		t.Errorf("after save:\n%s", f)
	}
	m = typeIn(m, "maria") // пароль в поле: тоже затирается
	m = typeIn(press(m, "enter"), "pw")
	pass, inField := m.user.accounts[0].pass, m.user.text[fieldPass]
	mm, _ := m.quit()
	if string(pass) != "\x00\x00\x00\x00\x00\x00" || string(inField) != "\x00\x00" {
		t.Errorf("quit did not wipe the passwords: %q, %q", string(pass), string(inField))
	}
	_ = mm
}

// Сложность пароля: частые и короткие — ноль дисков, длинные и смешанные —
// все пять; имя внутри пароля не считается.
func TestStrength(t *testing.T) {
	for _, c := range []struct {
		pass, name string
		min, max   int
	}{
		{"", "", 0, 0},
		{"password", "", 0, 0},
		{"12345678", "", 0, 0},
		{"aaaaaaaa", "", 0, 1},
		{"kitten", "", 1, 2},
		{"Tr0ub4dor&3", "", 5, 5},
		{"correct horse battery staple", "", 5, 5},
		{"alexalex1", "alex", 0, 1},
	} {
		if g := dialsGreen(strengthBits([]rune(c.pass), c.name)); g < c.min || g > c.max {
			t.Errorf("%q: %d green dials, want %d..%d", c.pass, g, c.min, c.max)
		}
	}
	if a := strengthAdvice([]rune("kittens!"), 2); a != "add digits" {
		t.Errorf("advice %q, want add digits", a)
	}
}

// Экран user: цепочка шагов, поле текущего шага, Caps Lock, сложность,
// совпадение повтора; замок — картинкой, когда известен размер знака.
func TestUserScreen(t *testing.T) {
	m := newModel()
	m.width, m.height = 160, 50
	m.cursor = itemUser
	m = press(m, "enter")
	f := frame(m)
	for _, want := range []string{"name ──→ password ──→ repeat", "name", "caps", "login name"} {
		if !strings.Contains(f, want) {
			t.Errorf("screen has no %q:\n%s", want, f)
		}
	}
	m = press(typeIn(m, "alex"), "enter")
	m = typeIn(m, "A")
	if !m.user.caps || !strings.Contains(frame(m), "CAPS") {
		t.Error("capital without shift: caps lock not shown")
	}
	m = typeIn(m, "bc")
	if f := frame(m); !strings.Contains(f, "strength") || !strings.Contains(f, "***") || strings.Contains(f, "Abc") {
		t.Errorf("password step:\n%s", f)
	}
	m = press(m, "enter")
	m = typeIn(m, "Abc")
	if !m.user.matches() || !strings.Contains(frame(m), "passwords match") {
		t.Error("repeat matches: not shown")
	}

	// Замок: при известном размере знака — картинка справа от поля.
	m.cw, m.ch = 10, 20
	if !m.lockFits(m.rightWidth(m.width)) {
		t.Fatal("lock does not fit at 160 columns")
	}
	spec := m.lockSpec()
	if spec.Rows != lockRows || spec.Cols < 10 {
		t.Errorf("lock %dx%d", spec.Cols, spec.Rows)
	}
	if f := frame(m); !strings.Contains(f, "┬") {
		t.Errorf("lock cell not fenced:\n%s", f)
	}
}

// Картинка замка: дужка — полоса из двух линий, корпус — контур, диски —
// своими цветами.
func TestLockImage(t *testing.T) {
	st := theme.New(true)
	dials := []color.Color{st.Active, st.Active, st.Color(theme.Seen), st.Color(theme.Seen), st.Color(theme.Seen)}
	w, h := 60, 80 // поле один к одному
	img := drawLock(st, w, h, 1, st.Color(theme.Seen), dials).Image()
	at := func(x, y int) color.NRGBA { return img.NRGBAAt(x, y) }
	if c := at(30, 9); c.A == 0 { // верх дужки
		t.Error("no shackle")
	}
	if c := at(30, 40); c.A == 0 || c.R <= c.G { // верх корпуса — цвета обводки
		t.Errorf("body outline %v, want red", c)
	}
	first, last := at(11, 58), at(49, 58) // середины первого и последнего дисков
	if first.G <= first.R || last.R <= last.G {
		t.Errorf("dials: first %v, last %v", first, last)
	}
	if c := at(30, 30); c.A != 0 { // внутри дужки — пусто
		t.Errorf("inside the shackle: %v", c)
	}
	if c := at(30, 12); c.A != 0 { // между линиями полосы — пусто
		t.Errorf("inside the shackle: %v", c)
	}
}

// Несколько пользователей: второй добавляется в ту же форму, имя не
// повторяется; Tab — в список и обратно, F — admin/user (последнего
// администратора — нельзя), X → Enter удаляет.
func TestUsersList(t *testing.T) {
	m := newModel()
	m.width, m.height = 160, 50
	m.cursor = itemUser
	m = press(m, "enter")
	m = fillUser(m, "alex", "a1", "a1")
	m = fillUser(m, "alex", "b2", "b2")
	if m.user.err == "" || len(m.user.accounts) != 1 {
		t.Fatalf("same name twice: err %q, %d users", m.user.err, len(m.user.accounts))
	}
	m = press(press(press(press(m, "backspace"), "backspace"), "backspace"), "backspace")
	m = fillUser(m, "maria", "b2", "b2")
	if m.value[itemUser] != "alex, maria" {
		t.Fatalf("value %q, want alex, maria", m.value[itemUser])
	}
	if !m.user.accounts[0].admin || m.user.accounts[1].admin {
		t.Fatal("first must be admin, second not")
	}

	m = press(m, "tab")
	if !m.user.inList || m.user.row != 1 {
		t.Fatalf("tab: inList %v, row %d", m.user.inList, m.user.row)
	}
	m = press(m, "f")
	if !m.user.accounts[1].admin || !strings.Contains(frame(m), "admin") {
		t.Fatal("f: maria not admin")
	}
	m = press(press(m, "f"), "up")
	m = press(m, "f") // alex — единственный администратор
	if !m.user.accounts[0].admin || !strings.Contains(frame(m), "only admin") {
		t.Fatal("the only admin was demoted")
	}

	m = press(m, "x")
	m = press(m, "x") // повторное X — ничего
	if !m.user.ask || !strings.Contains(frame(m), "delete?") {
		t.Fatal("x: no delete? question")
	}
	m = press(m, "esc")
	if m.user.ask || len(m.user.accounts) != 2 || !m.inside {
		t.Fatal("esc must only clear the question")
	}
	m = press(press(m, "x"), "enter") // удалили администратора — им стала maria
	if len(m.user.accounts) != 1 || m.value[itemUser] != "maria" || !m.user.accounts[0].admin {
		t.Fatalf("deleted: %d users, value %q", len(m.user.accounts), m.value[itemUser])
	}
	m = press(m, "tab")
	if m.user.inList || !m.inside {
		t.Fatal("tab: not back to the form")
	}

	// Удалили последнего — пункт снова не настроен.
	m = press(press(press(m, "tab"), "x"), "enter")
	if m.done[itemUser] || m.user.inList {
		t.Error("no users left: item still done")
	}
}
