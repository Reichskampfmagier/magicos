package main

import (
	"encoding/json"
	"testing"
)

// Два рабочих стола: «1» (с панелью сверху) с плавающими часами и «2»,
// где фокус — на обычном окне.
const sampleTree = `{"id":1,"type":"root","nodes":[
 {"id":2,"type":"output","rect":{"x":0,"y":0,"width":1920,"height":1080},"nodes":[
  {"id":3,"type":"workspace","name":"1","rect":{"x":0,"y":25,"width":1920,"height":1050},
   "nodes":[{"id":4,"type":"con","pid":7,"rect":{"x":0,"y":25,"width":1920,"height":1050}}],
   "floating_nodes":[{"id":9,"type":"floating_con","app_id":"magicos-clock","pid":42,"rect":{"x":599,"y":352,"width":721,"height":401}}]},
  {"id":5,"type":"workspace","name":"2","rect":{"x":0,"y":25,"width":1920,"height":1050},
   "nodes":[{"id":6,"type":"con","pid":8,"focused":true}]}]}]}`

func tree(t *testing.T) swayNode {
	t.Helper()
	var n swayNode
	if err := json.Unmarshal([]byte(sampleTree), &n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestFindAndSpot(t *testing.T) {
	w, ws, ok := find(tree(t), func(n swayNode) bool { return n.PID == 42 })
	if !ok || w.ID != 9 || !w.floating || ws.Name != "1" {
		t.Fatalf("found %+v on %q", w, ws.Name)
	}
	// Центр: 1920·⅔ = 1280 и 25 + 1050/3 = 375.
	if x, y := spot(w.Rect, ws.Rect); x != 1280-721/2 || y != 25+350-401/2 {
		t.Fatalf("spot %d,%d", x, y)
	}
	if w, _, _ := find(tree(t), func(n swayNode) bool { return n.PID == 7 }); w.floating {
		t.Fatal("tiled window found as floating")
	}
}

// Окно больше, чем помещается от точки до края, — прижимается к краю.
func TestSpotStaysOnScreen(t *testing.T) {
	if x, y := spot(swayRect{0, 0, 700, 500}, swayRect{0, 0, 800, 600}); x != 100 || y != 0 {
		t.Fatalf("got %d,%d", x, y)
	}
}

// win+w: часы на другом столе — перенести на стол с фокусом; на этом —
// спрятать (а --show — только дать фокус); спрятанные — достать; нет
// часов — открыть.
func TestDecide(t *testing.T) {
	n := tree(t)
	if what, id, ws := decide(n, true); what != toggleBring || id != 9 || ws != "2" {
		t.Fatalf("other workspace: %d %d %q", what, id, ws)
	}
	n.Nodes[0].Nodes[1].Nodes[0].Focused = false
	n.Nodes[0].Nodes[0].Nodes[0].Focused = true // фокус — на столе «1», где часы
	if what, id, _ := decide(n, true); what != toggleHide || id != 9 {
		t.Fatalf("same workspace: %d", what)
	}
	if what, _, _ := decide(n, false); what != toggleFocus {
		t.Fatalf("same workspace, --show: %d", what)
	}
	ws := n.Nodes[0].Nodes[0].Name
	n.Nodes[0].Nodes[0].Name = Scratchpad // часы спрятаны
	if what, id, _ := decide(n, true); what != toggleShow || id != 9 {
		t.Fatalf("hidden: %d", what)
	}
	n.Nodes[0].Nodes[0].Name = ws
	n.Nodes[0].Nodes[0].Floating = nil
	if what, _, _ := decide(n, true); what != toggleOpen {
		t.Fatalf("no clock: %d", what)
	}
	if q := quote(`a "b"`); q != `"a \"b\""` {
		t.Fatalf("quote: %s", q)
	}
}
