package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"magicos/internal/theme"
)

// layersBase — база со слоями:
//
//	день.md + день.md.layers/ (разбор.md, фото.png, глубже/)
//	Linux.md + Linux/ (обычная папка)  ничей.md.layers/ (родителя нет)
//	фото.png + фото.png.layers/ (родитель — не заметка)
func layersBase(t *testing.T) string {
	t.Helper()
	b := filepath.Join(t.TempDir(), "база")
	for _, d := range []string{MarkerDir, "день.md.layers/глубже", "Linux", "ничей.md.layers", "фото.png.layers"} {
		os.MkdirAll(filepath.Join(b, d), 0o700)
	}
	for _, f := range []string{"день.md", "день.md.layers/разбор.md", "день.md.layers/фото.png", "день.md.layers/глубже/x.md",
		"Linux.md", "Linux/внутри.md", "ничей.md.layers/a.md", "фото.png", "фото.png.layers/b.md"} {
		os.WriteFile(filepath.Join(b, f), []byte("x\n"), 0o600)
	}
	return b
}

// Слои — под родителем, сдвинуты вправо, без треугольника; папка-спутник не
// видна, папки внутри неё — тоже. Обычная папка с тем же именем, спутник
// без родителя и спутник не заметки — обычные папки.
func TestLayersView(t *testing.T) {
	m := treeModel(t, layersBase(t))
	want := []string{" ▸ Linux", " ▸ ничей.md.layers", " ▸ фото.png.layers", "   Linux", "   день", "   ↑ разбор", "   ↑   фото.png", "   фото.png"}
	if got := treeText(m); !slices.Equal(got, want) {
		t.Fatalf("дерево:\n%q\nждали:\n%q", got, want)
	}
	for _, r := range m.tree.rows {
		if r.layer != (filepath.Dir(r.path) == "день.md.layers") {
			t.Errorf("%s: layer=%v", r.path, r.layer)
		}
	}
	// Слой на ступень тусклее файла.
	row := func(p string) treeRow {
		for _, r := range m.tree.rows {
			if r.path == p {
				return r
			}
		}
		t.Fatalf("нет строки %q", p)
		return treeRow{}
	}
	lay := m.treeLine(m.st, row("день.md.layers/разбор.md"), 30, false)
	file := m.treeLine(m.st, row("день.md"), 30, false)
	if lineFg(lay, "разбор") == lineFg(file, "день") || lineFg(lay, "разбор") != lineFg(m.st.Row.Render("разбор"), "разбор") {
		t.Errorf("слой не тусклее:\n%q\n%q", lay, file)
	}
}

// ← на слое — к родителю; на слое новое кладётся в папку родителя, а не в
// папку-спутник; пропал слой под курсором — курсор у родителя.
func TestLayersKeys(t *testing.T) {
	m := treeModel(t, layersBase(t))
	m = at(t, m, "день.md.layers/фото.png")
	if d := m.targetDir(m.tree.index()); d != "" {
		t.Errorf("новое на слое — в %q", d)
	}
	m = drive(t, m, leftKey)
	if m.tree.cur != "день.md" {
		t.Fatalf("← на слое: %q", m.tree.cur)
	}
	m.tree.cur = "день.md.layers/пропал.md"
	if r := m.tree.rows[m.tree.index()]; r.path != "день.md" {
		t.Errorf("пропавший слой: курсор на %q", r.path)
	}
}

// Слой, созданный снаружи, появляется сам; появилась папка-спутник —
// её файлы встают под родителем.
func TestLayersWatch(t *testing.T) {
	m := treeModel(t, layersBase(t))
	ch := make(chan tea.Msg, 64)
	w, err := newTreeWatch(m.base, func(msg tea.Msg) { ch <- msg })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(w.Close)
	m.watch = w
	m.syncWatch()
	if _, ok := m.watch.dirs["день.md.layers"]; !ok {
		t.Fatalf("за спутником не следит: %v", m.watch.dirs)
	}
	b := m.base
	os.WriteFile(filepath.Join(b, "день.md.layers", "ещё.md"), nil, 0o600)
	m = changed(t, m, ch)
	if !slices.Contains(treeText(m), "   ↑ ещё") {
		t.Fatalf("новый слой: %q", treeText(m))
	}
	os.Mkdir(filepath.Join(b, "Linux.md.layers"), 0o700)
	m = changed(t, m, ch)
	os.WriteFile(filepath.Join(b, "Linux.md.layers", "ядро.md"), nil, 0o600)
	m = changed(t, m, ch)
	got := treeText(m)
	if i := slices.Index(got, "   Linux"); i < 0 || i+1 >= len(got) || got[i+1] != "   ↑ ядро" {
		t.Fatalf("новый спутник: %q", got)
	}
}

// dragRow — перетащить строку from на строку to мышью (alt — с Alt).
func dragRow(t *testing.T, m model, from, to string, alt bool) model {
	t.Helper()
	row := func(p string) int {
		for i, r := range m.tree.rows {
			if r.path == p {
				return i + 1 - m.tree.top
			}
		}
		t.Fatalf("нет %q в %q", p, treeText(m))
		return 0
	}
	var mod tea.KeyMod
	if alt {
		mod = tea.ModAlt
	}
	m = drive(t, m, tea.MouseClickMsg{X: 3, Y: row(from), Button: tea.MouseLeft})
	m = drive(t, m, tea.MouseMotionMsg{X: 3, Y: row(to), Button: tea.MouseLeft, Mod: mod})
	return drive(t, m, tea.MouseReleaseMsg{X: 3, Y: row(to), Button: tea.MouseLeft, Mod: mod})
}

// Вложить — перетащить с Alt: файл встаёт слоем, папка-спутник
// появляется сама; без Alt — обычный перенос, так слой вынимают, и пустая
// папка-спутник удаляется сама. Отмена возвращает всё. Отказы словом.
func TestLayersNest(t *testing.T) {
	b := layersBase(t)
	os.WriteFile(filepath.Join(b, "другая.md"), []byte("x\n"), 0o600)
	m := treeModel(t, b)
	m = dragRow(t, m, "Linux.md", "другая.md", true)
	if !has(t, filepath.Join(b, "другая.md.layers", "Linux.md")) || m.tree.cur != "другая.md.layers/Linux.md" || m.err != "" {
		t.Fatalf("вложить: курсор %q, ошибка %q", m.tree.cur, m.err)
	}
	if got := treeText(m); !slices.Contains(got, "   ↑ Linux") {
		t.Fatalf("слой не виден: %q", got)
	}
	// Над слоем — к его родителю.
	m = dragRow(t, m, "день.md.layers/разбор.md", "другая.md.layers/Linux.md", true)
	if !has(t, filepath.Join(b, "другая.md.layers", "разбор.md")) {
		t.Fatalf("на слой: %q", m.err)
	}
	// Вынуть: без Alt на файл в корне — в корень; последний слой ушёл —
	// спутника нет.
	m = dragRow(t, m, "другая.md.layers/Linux.md", "другая.md", false)
	m = dragRow(t, m, "другая.md.layers/разбор.md", "другая.md", false)
	if !has(t, filepath.Join(b, "Linux.md")) || has(t, filepath.Join(b, "другая.md.layers")) {
		t.Fatalf("вынуть: %q", m.err)
	}
	// Отмена: слой снова в спутнике (он появляется заново).
	m = dkeys(t, m, ctrlZ)
	if !has(t, filepath.Join(b, "другая.md.layers", "разбор.md")) {
		t.Fatalf("отмена: %q", m.err)
	}
	m = dkeys(t, m, ctrlZ, ctrlZ, ctrlZ)
	if !has(t, filepath.Join(b, "день.md.layers", "разбор.md")) || !has(t, filepath.Join(b, "Linux.md")) || has(t, filepath.Join(b, "другая.md.layers")) {
		t.Fatalf("всё назад: %q", m.err)
	}
	// Отказы: папка, не заметка, файл со своими слоями.
	n := journalLen(b)
	for _, c := range []struct{ from, to, err string }{
		{"Linux", "другая.md", "notes and journals only"},
		{"фото.png", "другая.md", "notes and journals only"},
		{"другая.md", "Linux", "notes and journals only"},
		{"день.md", "другая.md", "день.md: has layers"},
	} {
		m = dragRow(t, m, c.from, c.to, true)
		if m.err != c.err || journalLen(b) != n {
			t.Errorf("%s → %s: ошибка %q", c.from, c.to, m.err)
		}
	}
}

// Переименование, перенос и удаление родителя — вместе со слоями, одним
// действием, с отменой. Место для слоёв занято — отказ, ничего не тронуто.
func TestLayersParentOps(t *testing.T) {
	b := layersBase(t)
	m := treeModel(t, b)
	n := journalLen(b)
	m = at(t, m, "день.md")
	m = dkeys(t, m, ctrlN, tea.KeyPressMsg{Code: tea.KeyBackspace, Mod: tea.ModCtrl})
	m = dkeys(t, m, txt("ночь")...)
	m = dkeys(t, m, enterKey)
	if !has(t, filepath.Join(b, "ночь.md.layers", "разбор.md")) || has(t, filepath.Join(b, "день.md.layers")) || journalLen(b) != n+1 {
		t.Fatalf("переименование: %q", m.err)
	}
	m = dkeys(t, m, ctrlZ)
	if !has(t, filepath.Join(b, "день.md.layers", "разбор.md")) || !has(t, filepath.Join(b, "день.md")) {
		t.Fatalf("отмена переименования: %q", m.err)
	}
	// Перенос в папку.
	m = at(t, m, "день.md")
	m = dkeys(t, m, ctrlX)
	m = at(t, m, "Linux")
	m = dkeys(t, m, ctrlV)
	if !has(t, filepath.Join(b, "Linux", "день.md.layers", "разбор.md")) || !has(t, filepath.Join(b, "Linux", "день.md")) {
		t.Fatalf("перенос: %q", m.err)
	}
	if got := treeText(m); !slices.Contains(got, "     ↑ разбор") {
		t.Fatalf("слои в папке: %q", got)
	}
	m = dkeys(t, m, ctrlZ)
	// Удаление — в корзину вместе со слоями; отмена — назад оба.
	m = at(t, m, "день.md")
	m = dkeys(t, m, altX, enterKey)
	if has(t, filepath.Join(b, "день.md")) || has(t, filepath.Join(b, "день.md.layers")) {
		t.Fatalf("удаление: %q", m.err)
	}
	m = dkeys(t, m, ctrlZ)
	if !has(t, filepath.Join(b, "день.md.layers", "разбор.md")) || !has(t, filepath.Join(b, "день.md")) {
		t.Fatalf("отмена удаления: %q", m.err)
	}
	// Слоям нового имени место занято — отказ.
	os.Mkdir(filepath.Join(b, "ночь.md.layers"), 0o700)
	n = journalLen(b)
	m = at(t, m, "день.md")
	m = dkeys(t, m, ctrlN, tea.KeyPressMsg{Code: tea.KeyBackspace, Mod: tea.ModCtrl})
	m = dkeys(t, m, txt("ночь")...)
	m = dkeys(t, m, enterKey)
	if !strings.Contains(m.err, "ночь.md.layers") || !has(t, filepath.Join(b, "день.md")) || has(t, filepath.Join(b, "ночь.md")) || journalLen(b) != n {
		t.Fatalf("занято: %q", m.err)
	}
}

// Меню создания на заметке и слое — только note и folder: слой создаётся
// перетаскиванием. Новая заметка на слое — рядом с родителем.
func TestLayersCreate(t *testing.T) {
	b := layersBase(t)
	m := treeModel(t, b)
	m = at(t, m, "день.md.layers/разбор.md")
	m = dkeys(t, m, ctrlA)
	if got := strings.Join(treeText(m), "\n"); strings.Contains(got, "layer\n") || strings.Contains(got, "l layer") {
		t.Fatalf("layer в меню:\n%s", got)
	}
	m = dkeys(t, m, tea.KeyPressMsg{Code: 'n', Text: "n"})
	m = dkeys(t, m, txt("итог")...)
	m = dkeys(t, m, enterKey)
	if !has(t, filepath.Join(b, "итог.md")) || has(t, filepath.Join(b, "день.md.layers", "итог.md")) {
		t.Fatalf("новая на слое: %q %q", m.tree.cur, m.err)
	}
}

// Перетаскивание: между файлами — линия на их границе (файл — вместе со
// слоями) с отступом папки, над папкой и с Alt над заметкой — >> у неё;
// Alt действует сразу, без движения мыши. На своём месте и там, куда
// вложить нельзя, — ничего.
func TestDropPlace(t *testing.T) {
	b := layersBase(t)
	os.WriteFile(filepath.Join(b, "яма.md"), nil, 0o600)
	m := treeModel(t, b)
	m = at(t, m, "Linux")
	m = drive(t, m, rightKey)
	row := func(p string) int {
		return slices.IndexFunc(m.tree.rows, func(r treeRow) bool { return r.path == p })
	}
	drag := func(from, to string, mod tea.KeyMod) dropPlace {
		m = drive(t, m, tea.MouseClickMsg{X: 3, Y: row(from) + 1, Button: tea.MouseLeft})
		m = drive(t, m, tea.MouseMotionMsg{X: 3, Y: row(to) + 1, Button: tea.MouseLeft, Mod: mod})
		return m.dropTo()
	}
	gap := func(before string, depth int) dropPlace {
		return dropPlace{kind: dropGap, gap: row(before), depth: depth}
	}
	for _, c := range []struct {
		from, to string
		mod      tea.KeyMod
		want     dropPlace
	}{
		{"яма.md", "день.md", 0, gap("день.md", 0)},                      // вверх — над файлом
		{"Linux.md", "день.md", 0, gap("фото.png", 0)},                   // вниз — под его слоями
		{"Linux.md", "день.md.layers/разбор.md", 0, gap("фото.png", 0)},  // слой — вместе с файлом
		{"яма.md", "Linux/внутри.md", 0, gap("Linux/внутри.md", 1)},      // внутри папки — с отступом
		{"яма.md", "Linux", 0, dropPlace{kind: dropInto, path: "Linux"}}, // папка
		{"яма.md", "Linux", tea.ModAlt, dropPlace{}},                     // в папку не вкладывают
		{"фото.png", "день.md", tea.ModAlt, dropPlace{}},                 // картинку — тоже
		{"яма.md", "день.md.layers/разбор.md", tea.ModAlt, dropPlace{kind: dropInto, path: "день.md"}},
	} {
		if got := drag(c.from, c.to, c.mod); got != c.want {
			t.Errorf("%s → %s (%v): %+v, ждали %+v", c.from, c.to, c.mod, got, c.want)
		}
		m = drive(t, m, tea.MouseMotionMsg{X: 3, Y: row(c.from) + 1, Button: tea.MouseLeft})
		if got := m.dropTo(); got != (dropPlace{}) {
			t.Errorf("%s на своём месте: %+v", c.from, got)
		}
		n := journalLen(b)
		m = drive(t, m, tea.MouseReleaseMsg{X: 3, Y: row(c.from) + 1, Button: tea.MouseLeft})
		if journalLen(b) != n {
			t.Fatalf("%s: вернули на место, а перенеслось", c.from)
		}
	}
	// Alt нажали и отпустили, мышь стоит.
	drag("яма.md", "день.md", 0)
	m = drive(t, m, tea.KeyPressMsg{Code: tea.KeyLeftAlt, Mod: tea.ModAlt})
	if d := m.dropTo(); d.kind != dropInto || !strings.HasPrefix(ansi.Strip(m.treeRows(m.st, m.layout())[row("день.md")]), " >>") {
		t.Errorf("Alt: %+v", d)
	}
	mm, _ := m.Update(tea.KeyReleaseMsg{Code: tea.KeyLeftAlt})
	if d := mm.(model).dropTo(); d.kind != dropGap {
		t.Errorf("Alt отпущен: %+v", d)
	}
}

// Метки: > у курсора, ⧐ и фон — у файлов всех вкладок; на одной строке
// главнее курсор, а без фокуса курсора нет. Ширина строк не меняется.
func TestTreeMarksText(t *testing.T) {
	m := treeModel(t, layersBase(t))
	m = at(t, m, "день.md")
	line := func(p string) string {
		i := slices.IndexFunc(m.tree.rows, func(r treeRow) bool { return r.path == p })
		return m.treeBody(m.st, m.layout())[i]
	}
	m.file, m.tabs = "Linux.md", []string{"Linux.md"}
	for p, want := range map[string]string{"день.md": " > ▯ день", "Linux.md": " ⧐ ▯ Linux", "день.md.layers/разбор.md": "     ↑ ▯ разбор", "Linux": "   ▸ Linux"} {
		if got := strings.TrimRight(ansi.Strip(line(p)), " "); got != want {
			t.Errorf("%s: %q, ждали %q", p, got, want)
		}
	}
	bg := func(s string) bool { return strings.Contains(s, "48;2;") }
	if !bg(line("Linux.md")) || !bg(line("день.md")) || bg(line("фото.png")) {
		t.Error("фон — у открытого файла и курсора, и только у них")
	}
	m.file, m.tabs = "день.md.layers/разбор.md", []string{"Linux.md", "день.md.layers/разбор.md"}
	if got := line("Linux.md"); !bg(got) || !strings.HasPrefix(ansi.Strip(got), " ⧐ ") {
		t.Errorf("открыт в другой вкладке: %q", got)
	}
	if got := strings.TrimRight(ansi.Strip(line(m.file)), " "); got != " ⧐   ↑ ▯ разбор" {
		t.Errorf("открытый слой: %q", got)
	}
	m = at(t, m, m.file)
	if got := ansi.Strip(line(m.file)); !strings.HasPrefix(got, " > ") {
		t.Errorf("курсор на открытом: %q", got)
	}
	m.focus = focusEditor
	if got := ansi.Strip(line(m.file)); !strings.HasPrefix(got, " ⧐ ") {
		t.Errorf("открытый без фокуса: %q", got)
	}
	m = at(t, m, "день.md")
	if got := line("день.md"); bg(got) || strings.Contains(ansi.Strip(got), ">") {
		t.Errorf("курсор без фокуса: %q", got)
	}
	for i, r := range m.treeRows(m.st, m.layout()) {
		if w := ansi.StringWidth(r); w != m.layout().treeW {
			t.Errorf("строка %d шириной %d", i, w)
		}
	}
}

// Линия перемещения — в пути не больше одной: пока прежняя не дошла до
// терминала, новая ждёт; отпустили — линия убирается.
func TestDropLineOrder(t *testing.T) {
	m := treeModel(t, layersBase(t))
	m.cw, m.ch, m.bgKnown = 10, 20, true
	m.markPics.Delivered(m.syncMarkPics()().(tea.RawMsg))
	m.tree.press, m.tree.drag, m.tree.drop = "Linux.md", true, 4
	first := m.syncDrop()
	if first == nil {
		t.Fatal("линия не уходит")
	}
	m.tree.drop = -1
	if m.syncDrop() != nil {
		t.Fatal("вторая линия, пока первая в пути")
	}
	m.dropPic.delivered(first().(tea.RawMsg))
	second := m.syncDrop()
	if second == nil {
		t.Fatal("новая линия не ушла следом")
	}
	m.dropPic.delivered(second().(tea.RawMsg))
	if m.syncDrop() != nil {
		t.Fatal("та же линия — снова")
	}
	m.tree.drag = false
	last := m.syncDrop()
	if last == nil || !strings.Contains(last().(tea.RawMsg).Msg.(dropPayload).data, "a=d") {
		t.Fatal("линия не убрана")
	}
}

// Знак открытого файла появляется тусклым, потом горит, и кадры кончаются.
// У уже открытого и переименованного — горит сразу.
func TestOpenFlicker(t *testing.T) {
	m := treeModel(t, layersBase(t))
	m.now = time.Unix(100, 0)
	m.tabs = []string{"Linux.md"}
	m, cmd := m.lightUp(nil, nil)
	if cmd == nil || len(m.lit) != 1 {
		t.Fatalf("не мерцает: %v", m.lit)
	}
	since, base := m.lit["Linux.md"], lipgloss.NewStyle()
	bright := base.Foreground(m.st.Palette.OpenFile).GetForeground()
	if m.openStyle(base, "Linux.md").GetForeground() == bright {
		t.Error("появился сразу ярким")
	}
	was, changes := false, 0
	for i := 1; cmd != nil; i++ {
		if i > 40 {
			t.Fatal("кадры не кончаются")
		}
		m, cmd = m.flick(since.Add(time.Duration(i) * theme.PulseFrame))
		if on := m.openStyle(base, "Linux.md").GetForeground() == bright; on != was {
			was = on
			changes++
		}
	}
	if !was || changes != 1 || len(m.lit) != 0 {
		t.Errorf("кончилось: горит %v, смен %d, осталось %v", was, changes, m.lit)
	}
	if _, cmd := m.lightUp([]string{"Linux.md"}, nil); cmd != nil {
		t.Error("уже открытый мерцает")
	}
	if _, cmd := m.lightUp([]string{"старый.md"}, [][2]string{{"старый.md", "Linux.md"}}); cmd != nil {
		t.Error("переименованный мерцает")
	}
}
