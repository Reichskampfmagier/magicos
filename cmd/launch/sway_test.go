package main

import (
	"bytes"
	"testing"

	tea "charm.land/bubbletea/v2"

	"magicos/internal/theme"
)

const treeJSON = `{"id":1,"type":"root","nodes":[{"id":2,"type":"output","nodes":[{"id":3,"type":"workspace",
 "nodes":[{"id":78,"type":"con","app_id":"firefox","pid":10,"focused":true},
          {"id":94,"type":"con","app_id":"kitty","pid":11},
          {"id":5,"type":"con","nodes":[{"id":39,"type":"con","app_id":"org.telegram.desktop","pid":12}]}],
 "floating_nodes":[{"id":95,"type":"floating_con","app_id":"magicos-clock","pid":13},
                   {"id":60,"type":"floating_con","app_id":null,"window_properties":{"class":"Steam"},"pid":14}]}]}]}`

func TestParseTree(t *testing.T) {
	wins, err := parseTree([]byte(treeJSON))
	if err != nil {
		t.Fatal(err)
	}
	if len(wins) != 5 || !wins[0].Focused || wins[4].Class != "Steam" {
		t.Errorf("windows %+v", wins)
	}
}

func TestWindowsOf(t *testing.T) {
	wins, _ := parseTree([]byte(treeJSON))
	cases := []struct {
		a    app
		want int
	}{
		{app{ID: "firefox.desktop", WMClass: "firefox", Exec: []string{"/usr/lib/firefox/firefox"}}, 1},
		{app{ID: "org.telegram.desktop.desktop", WMClass: "TelegramDesktop", Exec: []string{"Telegram"}}, 1}, // WMClass не тот, но id файла совпал
		{app{ID: "steam.desktop", Exec: []string{"/usr/bin/steam"}}, 1},           // по имени программы, класс X11, регистр
		{app{ID: "kitty.desktop", Exec: []string{"kitty"}}, 1},
		{app{ID: "btop.desktop", Exec: []string{"btop"}, Terminal: true}, 0}, // окно kitty — не btop
		{app{ID: "foo.desktop", Exec: []string{"fire"}}, 0}, // только точное совпадение, не кусок
	}
	for _, c := range cases {
		if got := windowsOf(c.a, wins); len(got) != c.want {
			t.Errorf("%s: %d windows, want %d", c.a.ID, len(got), c.want)
		}
	}
}

// Повторный Enter перебирает окна: после того, что в фокусе.
func TestNextWindow(t *testing.T) {
	ws := []window{{ID: 1}, {ID: 2, Focused: true}, {ID: 3}}
	if nextWindow(ws).ID != 3 {
		t.Error("after the focused window comes the next one")
	}
	ws[1].Focused, ws[2].Focused = false, true
	if nextWindow(ws).ID != 1 {
		t.Error("after the last comes the first")
	}
	ws[2].Focused = false
	if nextWindow(ws).ID != 1 {
		t.Error("none focused — the first")
	}
}

func TestIPCFrame(t *testing.T) {
	var b bytes.Buffer
	if err := ipcSend(&b, ipcTree, []byte("{}")); err != nil {
		t.Fatal(err)
	}
	typ, data, err := ipcRead(&b)
	if err != nil || typ != ipcTree || string(data) != "{}" {
		t.Errorf("roundtrip: %d %q %v", typ, data, err)
	}
}

// Enter на запущенном — переключиться на окно, а не запускать второе.
func TestEnterFocusesRunning(t *testing.T) {
	t.Setenv("SWAYSOCK", "") // команда не должна дойти до настоящего sway
	m := newModel([]app{{ID: "firefox.desktop", Name: "Firefox", Exec: []string{"firefox"}}}, state{}, nil)
	m.wins = []window{{ID: 78, AppID: "firefox"}}
	if m.state(m.apps[0]) != theme.Active {
		t.Error("firefox must be running")
	}
	_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if cmd == nil {
		t.Fatal("enter must do something")
	}
	if msg := cmd(); msg == nil {
		t.Fatal("no message")
	} else if _, ok := msg.(focusedMsg); !ok {
		t.Errorf("enter on a running app must focus it, got %T", msg)
	}
}
