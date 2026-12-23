package main

import (
	"encoding/json"
	"os"
	"strings"

	"github.com/godbus/dbus/v5"

	"magicos/internal/theme"
)

// arkancrypt status --json — состояние архива для окошка Win+A
// (ArkanStatus.qml, графический слой quickshell): то же, что в окне, без
// поля пароля. Окошко рисует quickshell, а не kitty: только он надёжно
// видит, что Win отпустили. Ничего не меняет, пароль не спрашивает.

// statusJSON — одна строка JSON. State — имя цвета в Theme.qml.
type statusJSON struct {
	State    string     `json:"state"`
	Glyph    string     `json:"glyph"`
	Word     string     `json:"word"`
	Open     bool       `json:"open"` // штыри значка выдвинуты (iconOpen)
	Busy     []string   `json:"busy"` // кто держит файлы: чип «busy · …»
	Health   healthJSON `json:"health"`
	Data     string     `json:"data"`
	Free     string     `json:"free"`
	Place    string     `json:"place"` // где это место: home или disk (архив на другом диске)
	Errors   []string   `json:"errors"`
	Warnings []string   `json:"warnings"`
}

// healthJSON — строка health: состояние (имя цвета), глиф, слово, пояснение.
type healthJSON struct {
	State string `json:"state"`
	Glyph string `json:"glyph"`
	Word  string `json:"word"`
	Note  string `json:"note"`
}

func runStatus(p paths, args []string) {
	if len(args) != 1 || args[0] != "--json" {
		usage()
	}
	var sn snapshot
	conn, err := dbus.ConnectSystemBus()
	if err != nil {
		sn.err = err
	} else {
		defer conn.Close()
		sn = look(udisks{conn}, p)
	}
	if err := json.NewEncoder(os.Stdout).Encode(statusOf(p, sn)); err != nil {
		fail(err)
	}
}

func statusOf(p paths, sn snapshot) statusJSON {
	m := newModel(p, udisks{}, nil)
	m.loaded, m.snap = true, sn
	state, word := m.view()
	hs, hw, hn := sn.healthView()
	out := statusJSON{
		State:  theme.StateName(state),
		Glyph:  theme.Glyph(state),
		Word:   word,
		Open:   m.iconOpen(),
		Health: healthJSON{theme.StateName(hs), theme.Glyph(hs), hw, hn},
		Free:   strings.TrimSpace(humanSize(sn.free)),
		Place:  sn.place(),
	}
	out.Data = "–"
	if sn.hasUsed {
		out.Data = strings.TrimSpace(humanSize(sn.used))
	}
	if state == theme.Busy {
		out.Busy = holderNames(sn.holders)
	}
	out.Errors, out.Warnings = sn.notes()
	return out
}
