package main

import (
	"math"
	"strings"
	"testing"

	"magicos/internal/theme"
)

// layoutModel — место под Linux выбрано (249G на nvme0n1), открыт layout.
func layoutModel(t *testing.T) model {
	t.Helper()
	ramMiB = func() int64 { return 16 * gib }
	m := diskModel(t)
	m = press(press(to(t, m, "nvme0n1p2"), "x"), "enter")
	m = press(press(to(t, m, "free 49G"), "f"), "enter")
	m = press(m, "right")
	if !m.layout.on {
		t.Fatal("→ after picking space: layout not open")
	}
	return m
}

// typeSize — Enter, число (первая цифра заменяет старое), Enter на строке i.
func typeSize(m model, i part, v string) model {
	m.layout.row = int(i)
	m = press(m, "enter")
	for _, r := range v {
		m = press(m, string(r))
	}
	return press(m, "enter")
}

func TestLayout(t *testing.T) {
	m := layoutModel(t)
	f := &m.layout
	want := func(root, home, swap, free float64) {
		t.Helper()
		got := [nParts]float64{}
		for i := range nParts {
			got[i] = float64(m.layout.size[i]) / gib
		}
		exp := [nParts]float64{root, home, swap, free}
		for i := range nParts {
			if d := got[i] - exp[i]; d > 0.01 || d < -0.01 {
				t.Fatalf("sizes %.2f, want %.2f (msg %q)", got, exp, m.layout.msg)
			}
		}
	}
	home := float64(f.total)/gib - 108
	want(100, home, 8, 0)
	if fr := frame(m); !strings.Contains(fr, "/home") || !strings.Contains(fr, "auto") || !strings.Contains(fr, "layout") {
		t.Fatalf("layout screen:\n%s", fr)
	}

	// swap 4G: 4G поровну делят / и /home, которые не трогали.
	m = typeSize(m, partSwap, "4")
	want(102, home+2, 4, 0)

	// ↑ на /: +1G (до ровных) сразу, берёт /home — единственный
	// нетронутый; Esc — как было, Enter — готово.
	m.layout.row = int(partRoot)
	m = press(press(press(m, "enter"), "up"), "up")
	want(104, home, 4, 0)
	m = press(m, "esc")
	want(102, home+2, 4, 0)
	m = press(press(press(m, "enter"), "up"), "enter")
	want(103, home+1, 4, 0)

	// Оставить 50G свободными — тоже из /home.
	m = typeSize(m, partFree, "50")
	want(103, home-49, 4, 50)

	// Все обязательные тронуты: /home ← (до ровных гигабайт) отдаёт в
	// свободное.
	m.layout.row = int(partHome)
	m = press(press(press(m, "enter"), "down"), "enter")
	h2 := math.Ceil(home-49) - 1
	free := 50 + (home - 49 - h2)
	want(103, h2, 4, free)

	// Уменьшить свободное некому отдать.
	m.layout.row = int(partFree)
	m = press(press(press(m, "enter"), "down"), "enter")
	if m.layout.msg == "" {
		t.Error("free ← with every size set: no message")
	}
	want(103, h2, 4, free)

	// Больше, чем есть, — / не растёт за счёт удалённого: берётся
	// свободное, потом нельзя.
	m = typeSize(m, partRoot, "1000")
	want(103+free, h2, 4, 0)

	// Backspace в поле стирает, а не уходит назад.
	m.layout.row = int(partSwap)
	m = press(press(m, "enter"), "backspace")
	if !m.layout.on || !m.layout.edit || string(m.layout.text) != "" {
		t.Fatalf("backspace in field: on %v edit %v text %q", m.layout.on, m.layout.edit, string(m.layout.text))
	}
	m = press(m, "esc")
	want(103+free, h2, 4, 0)

	// R — «reset?», повторное R ничего, Enter — по умолчанию.
	m = press(press(m, "r"), "r")
	if !m.layout.ask || !strings.Contains(frame(m), "reset?") {
		t.Fatal("r: no reset? question")
	}
	m = press(m, "enter")
	want(100, home, 8, 0)

	// ← — назад к space; → снова — размеры те же (место то же).
	m = typeSize(m, partSwap, "6")
	m = press(m, "left")
	if m.layout.on || !m.inside {
		t.Fatal("←: not back to space")
	}
	m = press(m, "right")
	want(101, home+1, 6, 0)
}

// Enter на space без места под Linux — подсказка, layout не открывается.
func TestLayoutNeedsSpace(t *testing.T) {
	m := press(diskModel(t), "enter")
	if m.layout.on || m.space.msg == "" {
		t.Errorf("enter without space: layout %v, msg %q", m.layout.on, m.space.msg)
	}
}

// Шифрование: включить, пароль с повтором, пароль пользователя по F.
func TestCrypt(t *testing.T) {
	m := layoutModel(t)
	if m.done[itemDisk] {
		t.Fatal("layout not left yet: disk must not be done")
	}
	m = press(press(m, "left"), "right") // вышли из layout и вернулись
	if !m.done[itemDisk] {
		t.Fatal("space picked, layout visited, no encryption: disk must be done")
	}
	for range rowCrypt {
		m = press(m, "down")
	}
	m = press(m, "enter")
	if !m.layout.crypt || m.done[itemDisk] || !strings.Contains(frame(m), "passphrase") {
		t.Fatalf("enter on encryption: crypt %v, done %v", m.layout.crypt, m.done[itemDisk])
	}

	// Пользователей нет — F на пароле только объясняет.
	m = press(press(m, "down"), "f")
	if m.layout.menu || !strings.Contains(m.layout.msg, "no users") {
		t.Fatalf("f without users: menu %v, msg %q", m.layout.menu, m.layout.msg)
	}

	// Печать: буквы — в поле (f, r, j — не команды), Enter — к повтору.
	m = press(m, "enter")
	for _, r := range "frj1" {
		m = press(m, string(r))
	}
	m = press(m, "enter")
	if string(m.layout.pass[0]) != "frj1" || m.layout.row != rowRepeat || !m.layout.typing {
		t.Fatalf("typing: pass %q, row %d, typing %v", string(m.layout.pass[0]), m.layout.row, m.layout.typing)
	}
	for _, r := range "frj2" {
		m = press(m, string(r))
	}
	m = press(m, "enter")
	if m.done[itemDisk] || !strings.Contains(frame(m), "no match") {
		t.Fatal("different repeat: must not be done, must say no match")
	}
	m = press(press(m, "enter"), "backspace")
	m = press(press(m, "1"), "enter")
	if !m.done[itemDisk] || !strings.Contains(m.value[itemDisk], "luks") {
		t.Fatalf("matching repeat: done %v, value %q", m.done[itemDisk], m.value[itemDisk])
	}

	// F — список пользователей, Enter — пароль пользователя в оба поля.
	m.user.accounts = []account{{name: "anna", pass: []rune("x")}, {name: "bob", pass: []rune("secret-42")}}
	m = press(m, "f")
	m = press(press(m, "down"), "enter")
	if string(m.layout.pass[0]) != "secret-42" || !m.layout.passMatch() || m.layout.from != "bob" {
		t.Fatalf("copy from bob: pass %q, from %q", string(m.layout.pass[0]), m.layout.from)
	}
	if !strings.Contains(frame(m), "from bob") || !m.done[itemDisk] {
		t.Error("no «from bob» or disk not done")
	}
	m.layout.pass[0][0] = 'S' // копия, а не тот же пароль
	if string(m.user.accounts[1].pass) != "secret-42" {
		t.Error("user password changed with the copy")
	}

	// Выключить — пароль забыт.
	m.layout.row = rowCrypt
	m = press(m, "enter")
	if m.layout.crypt || m.layout.pass[0] != nil || !m.done[itemDisk] {
		t.Fatal("encryption off: password must be wiped, disk done")
	}
}

// Файловая система: Enter — список, выбор btrfs — место / у /home,
// обратно — / снова.
func TestFilesystem(t *testing.T) {
	m := layoutModel(t)
	total := m.layout.size[partRoot] + m.layout.size[partHome]
	m.layout.row = rowFS
	m = press(m, "enter")
	if fr := frame(m); !m.layout.fsMenu || !strings.Contains(fr, "btrfs") || !strings.Contains(fr, "pick it if unsure") {
		t.Fatalf("enter on filesystem: no list:\n%s", fr)
	}
	m = press(m, "down")
	if !strings.Contains(frame(m), "roll back") || m.layout.fs != fsExt4 {
		t.Fatal("down: hint must follow the cursor, fs must not change yet")
	}
	m = press(m, "enter")
	if m.layout.fsMenu || m.layout.fs != fsBtrfs || m.layout.size[partRoot] != 0 || m.layout.size[partHome] != total {
		t.Fatalf("btrfs: sizes %v", m.layout.size)
	}
	if !strings.Contains(m.value[itemDisk], "btrfs") {
		t.Errorf("value %q", m.value[itemDisk])
	}

	// / не меняется, а swap отдаёт место /home.
	m.layout.row = int(partRoot)
	m = press(m, "enter")
	if m.layout.edit || !strings.Contains(m.layout.msg, "btrfs") {
		t.Fatalf("enter on / with btrfs: edit %v, msg %q", m.layout.edit, m.layout.msg)
	}
	m = typeSize(m, partSwap, "2")
	if m.layout.size[partHome] != total+6*gib || m.layout.size[partRoot] != 0 {
		t.Fatalf("swap 2G with btrfs: sizes %v", m.layout.size)
	}

	// Обратно на ext4 буквой E — / снова 100G из /home.
	m.layout.row = rowFS
	m = press(press(m, "enter"), "e")
	if m.layout.fsMenu || m.layout.size[partRoot] != rootDefault || m.layout.size[partHome] != total+6*gib-rootDefault {
		t.Fatalf("back to ext4: sizes %v", m.layout.size)
	}
}

// Монолит: срезы снизу вверх, маленькие видны, справа от списка — подпись.
func TestMonolith(t *testing.T) {
	m := layoutModel(t)
	f := &m.layout
	f.size = [nParts]int64{100 * gib, 300 * gib, 1, 50 * gib}
	s := f.monoSlices()
	if len(s) != 4 || s[0].part != partRoot || s[3].part != partFree || s[0].lb != monoBottom {
		t.Fatalf("slices %+v", s)
	}
	if h := s[2].lb - s[2].lt; h < (monoBottom-monoTop)*0.02 {
		t.Errorf("tiny swap slice is %.2f high", h)
	}
	f.size[partSwap] = 0
	if len(f.monoSlices()) != 3 {
		t.Error("swap 0 must have no slice")
	}

	st := theme.New(true)
	img := drawMonolith(st, 70, 160, 1, f.monoSlices(), partHome, true).Image()
	green := 0
	for i := 0; i < len(img.Pix); i += 4 {
		if img.Pix[i+3] > 200 && int(img.Pix[i+1]) > int(img.Pix[i])+40 {
			green++
		}
	}
	if green < 200 {
		t.Errorf("monolith: %d green pixels", green)
	}

	m.cw, m.ch = 10, 20
	m = press(m, "down") // перерисовать
	if fr := frame(m); !strings.Contains(fr, "ext4 · 248G") || !strings.Contains(fr, "┬") {
		t.Errorf("no monolith cell:\n%s", fr)
	}
}
