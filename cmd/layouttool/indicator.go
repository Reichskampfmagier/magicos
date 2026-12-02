package main

import (
	"bufio"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"magicos/internal/theme"
	"magicos/internal/wl"
)

// layouttool --indicator — подпись раскладки прямо в поле ввода.
//
// Где курсор ввода, Wayland сообщает только методу ввода, а quickshell им
// быть не умеет. Поэтому помощник — метод ввода, который ничего не вводит
// (internal/wl InputMethod): он ставит в поле предварительный текст «● Ru»
// — подчёркнутый, на месте курсора, в поле не вставляется — и стирает его.
// Что показать, говорит круговое меню (quickshell, Indicator.qml) через
// сокет IndicatorSocket, строками:
//
//	show Ru 1   — «● Ru» (1 — раскладка включена; 0 — «○ Ru»)
//	hide        — убрать
//	quit        — убрать и выйти (in-field hint выключили)
//	grab        — забрать клавиатуру, пока открыто меню: поле остаётся в
//	              фокусе (подпись в нём меняется вслед за выбором), а клавиши
//	              приходят меню строками «key 105 1» (код evdev, нажата) и
//	              «mods 64» (зажатые модификаторы)
//	ungrab      — отдать клавиатуру полю
//
// В ответ помощник сообщает, есть ли сейчас поле с вводом Wayland:
// «active 1» / «active 0». Нет — меню рисует подпись само, у окна в фокусе.
//
// Помощник включают в layouttool (in-field hint, файл InfieldFile), и
// запускает его quickshell, пока включено. Выключено — места метода ввода
// он не занимает (fcitx, ibus свободны).

// IndicatorSocket — имя сокета помощника в XDG_RUNTIME_DIR.
const IndicatorSocket = "magicos-layout-indicator.sock"

// hintText — текст для команды от меню: «● Ru»; show=false — убрать;
// ok=false — непонятная команда.
func hintText(line string) (text string, show, ok bool) {
	f := strings.Fields(line)
	switch {
	case len(f) == 1 && f[0] == "hide":
		return "", false, true
	case len(f) == 3 && f[0] == "show" && (f[2] == "0" || f[2] == "1"):
		g := theme.GlyphInactive
		if f[2] == "1" {
			g = theme.GlyphActive
		}
		return g + " " + f[1], true, true
	}
	return "", false, false
}

// indicatorMain — помощник: метод ввода с подписью в поле.
func indicatorMain() {
	debug := os.Getenv("LAYOUTTOOL_DEBUG") != ""
	logf := func(f string, a ...any) {
		if debug {
			fmt.Fprintf(os.Stderr, f+"\n", a...)
		}
	}
	path := filepath.Join(os.Getenv("XDG_RUNTIME_DIR"), IndicatorSocket)
	if c, err := net.Dial("unix", path); err == nil {
		c.Close()
		return // помощник уже работает
	}
	os.Remove(path) // остался от упавшего
	ln, err := net.Listen("unix", path)
	if err != nil {
		fail(err)
	}
	defer os.Remove(path)

	im, err := wl.OpenInputMethod()
	if err != nil {
		fail(err)
	}

	// Меню (quickshell) — клиенты сокета: от них команды, им — «active».
	var mu sync.Mutex
	clients := map[net.Conn]bool{}
	active := false
	broadcast := func(line string) {
		mu.Lock()
		for c := range clients {
			fmt.Fprintln(c, line)
		}
		mu.Unlock()
	}
	tell := func(c net.Conn) {
		v := "0"
		if active {
			v = "1"
		}
		fmt.Fprintf(c, "active %s\n", v)
	}
	cmds := make(chan string)
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			mu.Lock()
			clients[c] = true
			tell(c)
			mu.Unlock()
			go func() {
				sc := bufio.NewScanner(c)
				for sc.Scan() {
					cmds <- sc.Text()
				}
				mu.Lock()
				delete(clients, c)
				mu.Unlock()
				c.Close()
			}()
		}
	}()

	var serial uint32
	want, shown := "", "" // что должно стоять в поле и что стоит
	apply := func() {
		if !active || want == shown {
			return
		}
		if err := im.Preedit(want, serial); err != nil {
			fail(err)
		}
		shown = want
	}
	for {
		select {
		case line := <-cmds:
			logf("cmd %q", line)
			switch strings.TrimSpace(line) {
			case "quit":
				want = ""
				apply()
				im.Close()
				return // место метода ввода свободно
			case "grab":
				if err := im.Grab(); err != nil {
					fail(err)
				}
				continue
			case "ungrab":
				if err := im.Ungrab(); err != nil {
					fail(err)
				}
				continue
			}
			t, show, ok := hintText(line)
			if !ok {
				continue
			}
			if !show {
				t = ""
			}
			want = t
			apply()
		case ev := <-im.Events():
			if s, ok := wl.Serial(ev); ok {
				serial = s
				apply() // поле только что стало активным — подпись после done
				continue
			}
			logf("event %T %+v", ev, ev)
			switch e := ev.(type) {
			case wl.Active:
				mu.Lock()
				active = e.On
				for c := range clients {
					tell(c)
				}
				mu.Unlock()
				shown = "" // у нового поля предварительного текста нет
			case wl.Key:
				p := "0"
				if e.Pressed {
					p = "1"
				}
				broadcast(fmt.Sprintf("key %d %s", e.Code, p))
			case wl.Modifiers:
				broadcast(fmt.Sprintf("mods %d", e.Depressed))
			case wl.Unavailable:
				fail(fmt.Errorf("another input method is running (fcitx, ibus?)"))
			}
		case err := <-im.Err():
			fail(err)
		}
	}
}
