package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"magicos/internal/theme"
)

var (
	space      = tea.KeyPressMsg{Code: tea.KeySpace, Text: " "}
	ctrlSpace  = tea.KeyPressMsg{Code: tea.KeySpace, Mod: tea.ModCtrl}
	shiftSpace = tea.KeyPressMsg{Code: tea.KeySpace, Mod: tea.ModShift}
)

// selected — выделенные строки, как на экране: по знаку слева.
func selected(m model) []string {
	var out []string
	for i, r := range m.treeBody(m.st, m.layout()) {
		if strings.HasPrefix(ansi.Strip(r), theme.GlyphSelect) {
			out = append(out, m.tree.rows[m.tree.top+i].path)
		}
	}
	return out
}

func wantSel(t *testing.T, m model, what string, want ...string) {
	t.Helper()
	if got := selected(m); !slices.Equal(got, want) || len(m.tree.marked) != len(want) {
		t.Fatalf("%s: выделено %q (%v), ждали %q", what, got, m.tree.marked, want)
	}
}

// Клавиши — как в ex; Esc снимает; свёрнутая папка уносит выделенное
// внутри; внизу — счётчик.
func TestSelectKeys(t *testing.T) {
	m := treeModel(t, treeBase(t))
	m = dkeys(t, at(t, m, "а.md"), space)
	wantSel(t, m, "Space", "а.md")
	m = dkeys(t, at(t, m, "журнал.brht"), ctrlSpace)
	wantSel(t, m, "Ctrl+Space", "а.md", "журнал.brht")
	if s := ansi.Strip(m.render()); !strings.Contains(s, " 2 sel ") {
		t.Error("нет счётчика")
	}
	m = dkeys(t, m, ctrlSpace)
	wantSel(t, m, "снова Ctrl+Space", "а.md")
	m = dkeys(t, at(t, m, "я"), space)
	m = dkeys(t, at(t, m, "Б.md"), shiftSpace)
	wantSel(t, m, "Shift+Space", "я", "а.md", "Б.md")
	m = dkeys(t, m, ctrlX, esc)
	wantSel(t, m, "Esc снял вырезанное", "я", "а.md", "Б.md")
	m = dkeys(t, m, esc)
	wantSel(t, m, "Esc")

	m = dkeys(t, at(t, m, "Папка"), rightKey)
	m = dkeys(t, at(t, m, "Папка/внутри.md"), space)
	m = dkeys(t, at(t, m, "а.md"), ctrlSpace)
	m = dkeys(t, at(t, m, "Папка"), leftKey)
	wantSel(t, m, "свернули", "а.md")
}

// Удаление: число в вопросе; папка с выделенным внутри — один раз; одна
// запись журнала, одна отмена. Одна выделенная — вопрос у неё.
func TestSelectDelete(t *testing.T) {
	b := treeBase(t)
	m := treeModel(t, b)
	m = dkeys(t, at(t, m, "Папка"), rightKey, space)
	m = dkeys(t, at(t, m, "Папка/внутри.md"), ctrlSpace)
	m = dkeys(t, at(t, m, "Б.md"), ctrlSpace)
	m = dkeys(t, at(t, m, "Папка"), altX)
	if !strings.Contains(strings.Join(treeText(m), "\n"), "delete 3?") || !slices.Equal(m.tree.pend, []string{"Папка", "Б.md"}) {
		t.Fatalf("вопрос: %q, удалит %q", treeText(m), m.tree.pend)
	}
	m = dkeys(t, m, enterKey)
	if m.err != "" || has(t, filepath.Join(b, "Папка")) || has(t, filepath.Join(b, "Б.md")) || !has(t, filepath.Join(b, "а.md")) || journalLen(b) != 1 {
		t.Fatalf("удаление: %q, записей %d", m.err, journalLen(b))
	}
	if m.tree.cur != "ссылка" {
		t.Errorf("курсор на %q", m.tree.cur)
	}
	wantSel(t, m, "после удаления")
	m = dkeys(t, m, ctrlZ)
	if m.err != "" || !has(t, filepath.Join(b, "Папка", "внутри.md")) || !has(t, filepath.Join(b, "Б.md")) {
		t.Fatalf("отмена: %q", m.err)
	}
	m = dkeys(t, at(t, m, "Б.md"), space)
	m = dkeys(t, at(t, m, "а.md"), altX)
	if m.tree.cur != "Б.md" || m.tree.confirm != "Б.md" {
		t.Fatalf("вопрос об одной: у %q", m.tree.confirm)
	}
	m = dkeys(t, m, enterKey)
	if has(t, filepath.Join(b, "Б.md")) || !has(t, filepath.Join(b, "а.md")) {
		t.Fatal("удалено не то")
	}
}

// Перенос: Ctrl+X, Ctrl+V; занятое имя — ошибка словом, остальное
// переносится, и это отменяется; папку в неё саму — отказ целиком.
func TestSelectMove(t *testing.T) {
	b := treeBase(t)
	os.WriteFile(filepath.Join(b, "я", "а.md"), []byte("занято"), 0o600)
	m := treeModel(t, b)
	m = dkeys(t, at(t, m, "а.md"), space)
	m = dkeys(t, at(t, m, "журнал.brht"), shiftSpace, ctrlX)
	m = dkeys(t, at(t, m, "я"), ctrlV)
	if !strings.Contains(m.err, "а.md") || !has(t, filepath.Join(b, "а.md")) || !has(t, filepath.Join(b, "я", "Б.md")) || !has(t, filepath.Join(b, "я", "журнал.brht")) {
		t.Fatalf("перенос: %q", m.err)
	}
	if got, _ := os.ReadFile(filepath.Join(b, "я", "а.md")); string(got) != "занято" || journalLen(b) != 1 {
		t.Fatalf("занятый: %q, записей %d", got, journalLen(b))
	}
	m = dkeys(t, m, ctrlZ)
	if m.err != "" || !has(t, filepath.Join(b, "Б.md")) || !has(t, filepath.Join(b, "журнал.brht")) {
		t.Fatalf("отмена: %q", m.err)
	}
	m = dkeys(t, m, esc)
	m = dkeys(t, at(t, m, "Б.md"), space)
	m = dkeys(t, at(t, m, "Папка"), ctrlSpace, ctrlX, ctrlV)
	if !strings.Contains(m.err, "into itself") || !has(t, filepath.Join(b, "Б.md")) {
		t.Fatalf("в себя: %q", m.err)
	}
}

// Мышь: тащат выделенную строку — едет всё выделенное; отпустили на
// выделенную — ничего; невыделенную — только она; с Alt — все слоями.
func TestSelectDrag(t *testing.T) {
	b := treeBase(t)
	m := treeModel(t, b)
	row := func(p string) int {
		return slices.IndexFunc(m.tree.rows, func(r treeRow) bool { return r.path == p }) + 1 - m.tree.top
	}
	drag := func(from, to string, mod tea.KeyMod) {
		m = drive(t, m, tea.MouseClickMsg{X: 5, Y: row(from), Button: tea.MouseLeft})
		m = drive(t, m, tea.MouseMotionMsg{X: 5, Y: row(to), Button: tea.MouseLeft, Mod: mod})
		m = drive(t, m, tea.MouseReleaseMsg{X: 5, Y: row(to), Button: tea.MouseLeft, Mod: mod})
	}
	m = dkeys(t, at(t, m, "а.md"), space)
	m = dkeys(t, at(t, m, "Б.md"), ctrlSpace)
	drag("а.md", "Б.md", tea.ModAlt)
	drag("а.md", "Б.md", 0)
	if journalLen(b) != 0 || m.err != "" {
		t.Fatalf("на выделенную: %q", m.err)
	}
	drag("журнал.brht", "я", 0)
	if !has(t, filepath.Join(b, "я", "журнал.brht")) || !has(t, filepath.Join(b, "а.md")) {
		t.Fatal("невыделенная — не одна")
	}
	wantSel(t, m, "после чужого", "а.md", "Б.md")
	drag("Б.md", "я/журнал.brht", tea.ModAlt)
	for _, f := range []string{"а.md", "Б.md"} {
		if !has(t, filepath.Join(b, "я", "журнал.brht.layers", f)) {
			t.Fatalf("слоем не стал %s: %q", f, m.err)
		}
	}
	m = dkeys(t, m, ctrlZ)
	m = dkeys(t, at(t, m, "а.md"), space)
	m = dkeys(t, at(t, m, "Б.md"), ctrlSpace)
	drag("Б.md", "Папка", 0)
	if !has(t, filepath.Join(b, "Папка", "а.md")) || !has(t, filepath.Join(b, "Папка", "Б.md")) || journalLen(b) != 2 {
		t.Fatalf("мышью: %q, записей %d", m.err, journalLen(b))
	}
}
