package menuwin

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

// toggleTreeJSON — дерево как у sway: два рабочих стола («1» и «2», фокус — на
// «2») и scratchpad. Окно меню (%s) может быть в любом из трёх или
// отсутствовать вовсе.
const toggleTreeJSON = `{"id":1,"type":"root","nodes":[
 {"id":2,"type":"output","rect":{"x":0,"y":0,"width":1920,"height":1080},"nodes":[
  {"id":3,"type":"workspace","name":"1","rect":{"x":0,"y":25,"width":1920,"height":1050},"nodes":[
   {"id":4,"type":"con","app_id":"firefox","pid":10}%s]},
  {"id":5,"type":"workspace","name":"2","rect":{"x":0,"y":25,"width":1920,"height":1050},"nodes":[
   {"id":6,"type":"con","pid":11,"focused":true}%s]},
  {"id":7,"type":"workspace","name":"__i3_scratch","rect":{"x":0,"y":0,"width":0,"height":0},"nodes":[],"floating_nodes":[%s]}]}]}`

const launchNode = `,{"id":42,"type":"con","app_id":"magicos-launch","pid":42}`

func TestDecide(t *testing.T) {
	cases := []struct {
		name string
		tree string // какое место занимает окно меню: "" (нет), "1", "2", scratchpad
		want int
	}{
		{"нет окна", "", ToggleOpen},
		{"на этом столе", "2", ToggleHide}, // фокус — на «2»
		{"на другом столе", "1", ToggleBring},
		{"спрятано", "__i3_scratch", ToggleShow},
	}
	for _, c := range cases {
		var s []string
		for _, where := range []string{"1", "2", "__i3_scratch"} {
			if where == c.tree {
				s = append(s, launchNode)
			} else {
				s = append(s, "")
			}
		}
		s[2] = strings.TrimPrefix(s[2], ",") // в scratchpad окно меню — единственное
		var n Node
		if err := json.Unmarshal([]byte(fmt.Sprintf(toggleTreeJSON, s[0], s[1], s[2])), &n); err != nil {
			t.Fatal(err)
		}
		got, _, _ := Window{AppID: "magicos-launch"}.Decide(n, true)
		if got != c.want {
			t.Errorf("%s: what = %d, want %d", c.name, got, c.want)
		}
	}
}
