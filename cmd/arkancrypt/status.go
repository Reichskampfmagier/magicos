package main

import (
	"encoding/json"
	"fmt"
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
	State    string   `json:"state"`
	Glyph    string   `json:"glyph"`
	Word     string   `json:"word"`
	Data     string   `json:"data"`
	Free     string   `json:"free"`
	Holders  []string `json:"holders"`
	More     int      `json:"more"` // держателей сверх показанных
	Errors   []string `json:"errors"`
	Note     string   `json:"note"`
	Warnings []string `json:"warnings"`
}

func runStatus(p paths, args []string) {
	if len(args) != 1 || args[0] != "--json" {
		fmt.Fprintln(os.Stderr, usageText)
		os.Exit(2)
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
	out := statusJSON{
		State: theme.StateName(state),
		Glyph: theme.Glyph(state),
		Word:  word,
		Free:  strings.TrimSpace(humanSize(sn.free)),
	}
	out.Data = "–"
	if sn.hasUsed {
		out.Data = strings.TrimSpace(humanSize(sn.used))
	}
	for i, h := range sn.holders {
		if i == MaxHolders {
			out.More = len(sn.holders) - i
			break
		}
		out.Holders = append(out.Holders, fmt.Sprintf("%s %d  %s", h.Name, h.PID, shortFile(sn.s.Mount, h.File)))
	}
	out.Errors, out.Warnings, out.Note = sn.notes()
	return out
}
