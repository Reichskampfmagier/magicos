package main

import (
	"encoding/json"
	"os"
)

// Круговое меню раскладок — графический слой, quickshell
// (dist/quickshell/magicos/LayoutMenu.qml). Данные ему даёт layouttool
// --menu-data: раскладки по порядку (не больше MaxRadial) и какая включена.
// Переключает раскладку меню само — командой sway.

// ShellUnit — служба графического слоя (quickshell), где живёт меню.
const ShellUnit = "magicos-shell.service"

// MaxRadial — сколько раскладок помещается на круговом меню.
const MaxRadial = 4

// menuData — данные для меню.
type menuData struct {
	Layouts []menuLayout `json:"layouts"`
	Active  int          `json:"active"` // -1 — неизвестно
}

type menuLayout struct {
	Label string `json:"label"` // «En»
	Desc  string `json:"desc"`  // «English (US)»
}

func newMenuData(ls []layout, k swayKeyboard) menuData {
	d := menuData{Layouts: []menuLayout{}, Active: -1}
	for _, l := range ls[:min(len(ls), MaxRadial)] {
		d.Layouts = append(d.Layouts, menuLayout{l.Label(), l.Desc})
	}
	if len(k.Names) == len(ls) && k.Active >= 0 && k.Active < len(d.Layouts) {
		d.Active = k.Active
	}
	return d
}

// printMenuData печатает данные меню в stdout.
func printMenuData(cat []layout) error {
	ls, k, err := current(cat)
	if err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(newMenuData(ls, k))
}
