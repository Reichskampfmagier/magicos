package main

import (
	"fmt"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"magicos/internal/theme"
)

// Сортировка дерева — как S в ex: Ctrl+S открывает меню на месте дерева,
// буква пункта выбирает сразу (с Shift — в обратную сторону), Enter или
// пробел — подсвеченный пункт, Esc закрывает. После выбора меню
// закрывается. Папки всегда сверху. Имя — по алфавиту, размер и даты —
// сначала больше и новее. Выбор — в настройках: имён из базы в нём нет.

// sortItem — пункт меню: буква, подпись, ключ.
type sortItem struct{ letter, name, key string }

var sortItems = []sortItem{
	{"n", "name", ""},
	{"s", "size", "size"},
	{"c", "created", "btime"},
	{"m", "modified", "mtime"},
}

// sortDefaultAsc — порядок ключа по умолчанию: имя — по возрастанию,
// размер и даты — по убыванию.
func sortDefaultAsc(key string) bool { return key == "" }

// sortAsc — текущий порядок: по возрастанию.
func (m model) sortAsc() bool { return sortDefaultAsc(m.set.TreeSort) != m.set.TreeRev }

// sortEntries — папки сверху, внутри групп — по key; одинаковые — по
// имени.
func sortEntries(list []entry, key string, asc bool) {
	slices.SortStableFunc(list, func(a, b entry) int {
		if a.dir != b.dir {
			if a.dir {
				return -1
			}
			return 1
		}
		c := 0
		switch key {
		case "size":
			c = cmpInt(a.size, b.size)
		case "mtime":
			c = a.mtime.Compare(b.mtime)
		case "btime":
			c = a.btime.Compare(b.btime)
		default:
			c = byName(a.name, b.name)
		}
		if !asc {
			c = -c
		}
		if c != 0 {
			return c
		}
		return byName(a.name, b.name)
	})
}

// byName — по имени без учёта регистра; одинаковые без регистра — по
// байтам.
func byName(a, b string) int {
	if c := strings.Compare(strings.ToLower(a), strings.ToLower(b)); c != 0 {
		return c
	}
	return strings.Compare(a, b)
}

func cmpInt(a, b int64) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

// sortKey — клавиша при открытом меню сортировки.
func (m model) sortKey(k string) (model, tea.Cmd) {
	t := &m.tree
	switch k {
	case "esc", "backspace":
		t.menu = false
		return m, nil
	case "up":
		t.sel = max(t.sel-1, 0)
		return m, nil
	case "down":
		t.sel = min(t.sel+1, len(sortItems)-1)
		return m, nil
	case "enter", "space", "shift+enter", "shift+space":
		return m.setSort(sortItems[t.sel].key, strings.HasPrefix(k, "shift+"))
	}
	for _, it := range sortItems {
		switch k {
		case it.letter:
			return m.setSort(it.key, false)
		case "shift+" + it.letter:
			return m.setSort(it.key, true)
		}
	}
	return m, nil
}

// setSort — сортировать по key (rev — обратно порядку по умолчанию),
// закрыть меню, запомнить. Курсор остаётся на своём файле.
func (m model) setSort(key string, rev bool) (model, tea.Cmd) {
	m.tree.menu = false
	m.set.TreeSort, m.set.TreeRev = key, rev
	for _, list := range m.tree.kids {
		sortEntries(list, key, m.sortAsc())
	}
	m.tree.build()
	m.tree.scroll(m.layout().h)
	return m, m.save()
}

// sortRows — меню сортировки на месте дерева: буква и имя, подсвеченный
// пункт — с фоном.
func (m model) sortRows(st theme.Styles, w int) []string {
	rows := make([]string, 0, len(sortItems))
	for i, it := range sortItems {
		text := ansi.Truncate(it.letter+" "+it.name, max(w-2, 1), "…")
		if i == m.tree.sel {
			rows = append(rows, "  "+st.Highlight(theme.Inactive).Render(text+strings.Repeat(" ", max(w-2-ansi.StringWidth(text), 0))))
			continue
		}
		rows = append(rows, "  "+st.Row.Render(text))
	}
	return rows
}

// sortHints — подсказки при открытом меню сортировки.
func (m model) sortHints() []theme.KeyHint {
	h := []theme.KeyHint{{Key: "esc", Do: "close"}, {Key: "space", Do: "pick"}}
	for _, it := range sortItems {
		h = append(h, theme.KeyHint{Key: it.letter, Do: it.name})
	}
	return append(h, theme.KeyHint{Key: "shift", Do: "reverse"})
}

// treeTitle — верхняя линия над деревом: «files» слева, сортировка справа
// — оранжевым, как в ex: ключ («A-z», size, created, modified) и стрелка
// направления.
func (m model) treeTitle(st theme.Styles, w int) string {
	left := title(st, "files", m.focus == focusTree, w)
	name := "A-z"
	for _, it := range sortItems[1:] {
		if it.key == m.set.TreeSort {
			name = it.name
		}
	}
	ind := st.SortKey.Render(name+" ") + m.sortArrow(st)
	iw := ansi.StringWidth(ind)
	lw := ansi.StringWidth(ansi.Strip(st.FrameLine(1) + st.TabRow([]theme.Tab{{Name: "files"}}, -1)))
	if lw+iw+3 > w {
		return left // узко: только подпись
	}
	head := ansi.Truncate(left, w-iw-3, "") // пробел, индикатор, пробел, «─»
	return head + " " + ind + " " + st.FrameLine(1)
}

// Стрелка сортировки — картинкой kitty на одну клетку, как в ex
// (theme.SortArrow): знаки стрелок из шрифта мелкие или пустые внутри.
// Картинки обеих стрелок передаются терминалу один раз на размер клетки;
// пока картинки нет или терминал не kitty — знак GlyphDesc/GlyphAsc.

// SortPicID — первый номер картинок стрелок у терминала (логотип —
// LogoID).
const SortPicID = 0x1A6100

// sortPicKey — ключ картинки стрелки: размер клетки, цвет и направление.
func (m model) sortPicKey(down bool) string {
	return fmt.Sprint("sort", m.cw, m.ch, m.st.Palette.SortKey, down)
}

// syncSortPics — передать терминалу картинки стрелок, которых у него ещё
// нет. Только когда цвет фона известен (как логотип, logo.go): к этому
// времени программа уже в полноэкранном режиме, а картинки обычного
// экрана kitty в нём не показывает.
func (m model) syncSortPics() tea.Cmd {
	if !m.open || !m.bgKnown || m.cw <= 0 || m.ch <= 0 || m.sortPics == nil {
		return nil
	}
	cw, ch, c := m.cw, m.ch, m.st.Palette.SortKey
	var specs []theme.PicSpec
	for _, down := range []bool{true, false} {
		specs = append(specs, theme.PicSpec{Key: m.sortPicKey(down), Cols: 1, Rows: 1,
			Draw: func() []byte { return theme.SortArrow(cw, ch, c, down) }})
	}
	return m.sortPics.Sync(specs)
}

// sortArrow — стрелка направления: картинкой, если она уже у терминала,
// иначе жирным знаком.
func (m model) sortArrow(st theme.Styles) string {
	down := !m.sortAsc()
	if m.cw > 0 && m.sortPics != nil && m.sortPics.Sent(m.sortPicKey(down)) {
		return theme.PlaceholderRow(m.sortPics.ID(m.sortPicKey(down)), 0, 1)
	}
	g := theme.GlyphDesc
	if !down {
		g = theme.GlyphAsc
	}
	return st.SortKey.Bold(true).Render(g)
}
