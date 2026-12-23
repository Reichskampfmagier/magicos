package main

import (
	"fmt"
	"slices"
	"strings"

	"magicos/internal/theme"
)

// Выделение в дереве — как в ex: Space — ровно строка под курсором,
// Ctrl+Space — добавить её или снять, Shift+Space (Alt+Space) — всё от
// последней выделенной до курсора. Удаление, вырезание и перетаскивание
// берут выделенное; ничего не выделено — строку под курсором. Esc снимает
// выделение.
//
// Выделено бывает только то, что видно: папку свернули или файл пропал —
// из выделения он уходит (build), и удалить невидимое нельзя.

// selectKey — клавиша выделения на строке i; ok — она для него.
func (t *treeState) selectKey(k string, i int) (ok bool) {
	if k != "space" && k != "ctrl+space" && k != "shift+space" && k != "alt+space" {
		return false
	}
	if i < 0 {
		return true
	}
	p := t.rows[i].path
	switch k {
	case "space":
		t.marked = map[string]bool{p: true}
	case "ctrl+space":
		if t.marked[p] {
			delete(t.marked, p)
		} else {
			t.mark(p)
		}
	default:
		a := slices.IndexFunc(t.rows, func(r treeRow) bool { return r.path == t.anchor })
		if a < 0 {
			a = i
		}
		for _, r := range t.rows[min(a, i) : max(a, i)+1] {
			t.mark(r.path)
		}
	}
	t.anchor = p
	return true
}

func (t *treeState) mark(p string) {
	if t.marked == nil {
		t.marked = map[string]bool{}
	}
	t.marked[p] = true
}

// pruneMarks — убрать из выделения то, чего нет среди строк.
func (t *treeState) pruneMarks() {
	if len(t.marked) == 0 {
		t.anchor = ""
		return
	}
	here := map[string]bool{}
	for _, r := range t.rows {
		here[r.path] = true
	}
	for p := range t.marked {
		if !here[p] {
			delete(t.marked, p)
		}
	}
	if !here[t.anchor] {
		t.anchor = ""
	}
}

// under — f это p или лежит в нём.
func under(f, p string) bool { return f == p || strings.HasPrefix(f, p+"/") }

// goesWith — f уйдёт вместе с p: лежит в папке p или это слой файла p.
func goesWith(f, p string) bool { return under(f, p) || under(f, p+LayersExt) }

// markedTop — выделенное сверху вниз, без того, что и так уйдёт вместе с
// выделенной папкой или файлом.
func (t *treeState) markedTop() []string {
	var out []string
	for _, r := range t.rows {
		if t.marked[r.path] && !slices.ContainsFunc(out, func(p string) bool { return goesWith(r.path, p) }) {
			out = append(out, r.path)
		}
	}
	return out
}

// targets — над чем действие: выделенное, иначе строка i.
func (t *treeState) targets(i int) []string {
	if len(t.marked) > 0 {
		return t.markedTop()
	}
	if i < 0 {
		return nil
	}
	return []string{t.rows[i].path}
}

// dragged — что тащат: нажали на выделенную строку — всё выделенное, иначе
// только её.
func (t *treeState) dragged() []string {
	if t.marked[t.press] {
		return t.markedTop()
	}
	return []string{t.press}
}

// isDragged — строка p сама среди того, что тащат: отпустить на неё —
// вернуть на место.
func (t *treeState) isDragged(p string) bool {
	return p == t.press || t.marked[t.press] && t.marked[p]
}

// askDelete — вопрос «delete?» у строки курсора. Выделена одна строка —
// курсор переходит на неё: вопрос стоит у того, что удалят. Несколько —
// в вопросе их число.
func (t *treeState) askDelete(i int) {
	t.pend = t.targets(i)
	if len(t.pend) == 0 {
		return
	}
	t.ask = "delete?"
	switch n := len(t.marked); {
	case n == 1:
		t.cur = t.pend[0]
	case n > 1:
		t.ask = fmt.Sprintf("delete %d?", n)
	}
	t.confirm = t.rows[t.index()].path
}

// treeCounts — подпись под деревом, как в ex: сколько выделено и вырезано.
func (m model) treeCounts(st theme.Styles) []string {
	var out []string
	if n := len(m.tree.marked); n > 0 {
		out = append(out, fmt.Sprintf("%d sel", n))
	}
	if n := len(m.tree.cut); n > 0 {
		out = append(out, fmt.Sprintf("%d cut", n))
	}
	if len(out) == 0 {
		return nil
	}
	return []string{" " + st.Row.Render(strings.Join(out, " · ")) + " "}
}
