package main

import (
	"image/color"
	"os"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"magicos/internal/theme"
)

// Пункт disk, первый шаг — space: где будет MagicOS. Справа:
//
//	 space ──▶ layout
//	──────────────────────────────────────────┬──────────────
//	 ▾ nvme0n1  Samsung SSD 990 PRO     1.8T   │
//	   ○ nvme0n1p4  ntfs  Windows recov 730M   │   картинка
//	   × nvme0n1p6  ext4  will be deleted 78G  │   диска,
//	   ● free             linux          120G  │   разбитая
//	 ▾ sda  …                                  │   на ячейки
//	                                           │
//	 ● linux: 198G on nvme0n1                  │   ssd · 1.8T
//
// Список — диски и их куски по порядку: разделы и свободные места.
//   - X на разделе — «delete?», Enter — раздел помечен к удалению (×,
//     красный): удалит его только установка. X на помеченном —
//     «restore?». X на месте под Linux — «reset?»: место снова не выбрано.
//   - F на разделе — поле размера: сжать или расширить (partsize.go).
//   - F на свободном месте или помеченном разделе — «use for linux?»,
//     Enter — под Linux (●, зелёный) идёт всё непрерывное место вокруг:
//     свободное и помеченное к удалению подряд. Место под Linux одно.
//   - X и F на строке диска — то же для всего диска: «wipe disk?» и
//     «use whole disk?».
//   - Смонтированное (◉, фиолетовый) трогать нельзя.
//   - Картинка справа — диска, на котором курсор, по его настоящему типу
//     (ssd, nvme, hdd).
//
// Подтверждение — общее правило: вопрос у строки, Enter — да, повторная
// клавиша ничего не меняет, Esc и любая другая клавиша снимают вопрос.

// uefi — компьютер загружен в режиме UEFI: загрузчик systemd-boot. Нет —
// старый BIOS: GRUB. Тесты подменяют.
var uefi = func() bool {
	_, err := os.Stat("/sys/firmware/efi")
	return err == nil
}

// minLinux — меньше места MagicOS не поместится.
const minLinux = 20 << 30

// askKind — вопрос у строки.
type askKind int

const (
	askNone askKind = iota
	askDelete
	askRestore
	askReset
	askLinux
	askWipe
	askWhole
)

var askText = [...]string{"", "delete?", "restore?", "reset?", "use for linux?", "wipe disk?", "use whole disk?"}

// askKey — клавиша, которая ставит вопрос (её повтор ничего не меняет).
var askKey = [...]string{"", "x", "x", "x", "f", "x", "f"}

// region — место под Linux: непрерывный кусок диска.
type region struct {
	ok         bool
	disk       int
	start, end uint64
}

// spaceForm — шаг space пункта disk.
type spaceForm struct {
	disks   []disk
	loaded  bool
	loadErr string

	row     int             // строка под курсором
	ask     askKind         // вопрос у строки
	msg     string          // почему не вышло (коралловым); "" — нет
	deleted map[string]bool // разделы к удалению (по пути)
	linux   region

	resized map[string]resizeOp // разделы, которым изменить размер (partsize.go)
	probes  map[string]probeMsg // до какого размера можно сжать — уже узнали
	probing string              // узнаём сейчас (путь); "" — нет
	size    sizeField           // открыто поле размера
}

// kindOf — тип диска di: от него зависит картинка.
func (f *spaceForm) kindOf(di int) diskKind { return f.disks[di].kind }

// rowRef — строка списка: диск и кусок; seg -1 — строка самого диска.
type rowRef struct{ disk, seg int }

// rows — строки списка по порядку.
func (f *spaceForm) rows() []rowRef {
	var out []rowRef
	for i, d := range f.disks {
		out = append(out, rowRef{i, -1})
		for j := range d.segs {
			out = append(out, rowRef{i, j})
		}
	}
	return out
}

// segState — состояние куска: под Linux, к удалению, смонтирован,
// свободен или просто раздел.
type segState int

const (
	stPart segState = iota
	stFree
	stDeleted
	stLinux
	stBusy
)

func (f *spaceForm) inLinux(di int, s segment) bool {
	l := f.linux
	return l.ok && l.disk == di && s.start >= l.start && s.end <= l.end
}

func (f *spaceForm) segState(di, si int) segState {
	s := f.disks[di].segs[si]
	switch {
	case f.inLinux(di, s):
		return stLinux
	case s.kind == segFree:
		return stFree
	case s.busy:
		return stBusy
	case f.deleted[s.path]:
		return stDeleted
	}
	return stPart
}

// usable — кусок можно отдать под Linux: свободен или раздел к удалению.
func (f *spaceForm) usable(di, si int) bool {
	st := f.segState(di, si)
	return st == stFree || st == stDeleted || st == stLinux
}

// around — непрерывное место вокруг куска si: свободное и помеченное к
// удалению подряд.
func (f *spaceForm) around(di, si int) region {
	a, b := si, si
	for a > 0 && f.usable(di, a-1) {
		a--
	}
	for b < len(f.disks[di].segs)-1 && f.usable(di, b+1) {
		b++
	}
	d := f.disks[di]
	// Удалённый раздел мог доходить до самого конца диска, а последний МиБ —
	// запасная таблица GPT: archinstall туда не пишет («Partition overlaps
	// backup GPT header»). Свободное место refree и так обрезает.
	return region{ok: true, disk: di, start: d.segs[a].start, end: min(d.segs[b].end, d.usableEnd())}
}

// syncDisk — пункт disk настроен, когда выбрано место под Linux (шаг
// layout — этап 7).
func (m *model) syncDisk() {
	l := m.space.linux
	// Готов — когда место выбрано и разметку посмотрели (вышли из layout).
	m.done[itemDisk], m.value[itemDisk] = l.ok && m.layout.cryptOK() && m.layout.visited, ""
	if l.ok {
		m.value[itemDisk] = m.space.disks[l.disk].name + " · " + humanSize(l.end-l.start)
		if m.layout.fs == fsBtrfs {
			m.value[itemDisk] += " · btrfs"
		}
		if m.layout.crypt {
			m.value[itemDisk] += " · luks"
		}
	}
}

// diskKey — клавиша в пункте disk.
func (m model) diskKey(k string) (tea.Model, tea.Cmd) {
	f := &m.space
	if f.ask != askNone {
		switch {
		case k == askKey[f.ask]:
			return m, nil // повторная клавиша ничего не меняет
		case k == "enter":
			f.apply()
			m.syncDisk()
		}
		f.ask = askNone
		return m, nil
	}
	rows := f.rows()
	f.msg = ""
	switch k {
	case "esc", "left", "q":
		m.inside = false
	case "up", "k":
		f.row = max(f.row-1, 0)
	case "down", "j":
		f.row = min(f.row+1, max(len(rows)-1, 0))
	case "enter", "right":
		if f.linux.ok { // место выбрано — дальше, к размерам
			p := f.bootPlan()
			m.layout.open(f.linux, p, p.how(f))
		} else {
			f.msg = "pick free space for linux first: f"
		}
	case "x", "f":
		if len(rows) == 0 {
			break
		}
		if r := rows[f.row]; k == "f" && r.seg >= 0 && f.segState(r.disk, r.seg) == stPart {
			return m.resizeKey(r)
		}
		f.ask, f.msg = f.question(rows[f.row], k)
	}
	return m, nil
}

// question — какой вопрос ставит клавиша k у строки r, или почему нельзя.
func (f *spaceForm) question(r rowRef, k string) (askKind, string) {
	d := f.disks[r.disk]
	if r.seg < 0 { // строка диска
		switch {
		case d.busy():
			return askNone, "disk " + d.name + " is in use"
		case k == "x":
			return askWipe, ""
		case d.size < minLinux:
			return askNone, "too small: magicos needs " + humanSize(minLinux)
		}
		return askWhole, ""
	}
	s := d.segs[r.seg]
	switch st := f.segState(r.disk, r.seg); {
	case st == stBusy:
		return askNone, s.name + " is in use"
	case k == "x" && st == stLinux:
		return askReset, ""
	case k == "x" && st == stDeleted:
		return askRestore, ""
	case k == "x" && st == stPart:
		return askDelete, ""
	case k == "f" && (st == stFree || st == stDeleted) && !uefi() && d.table == "dos" && d.logical():
		// Логические разделы MBR archinstall не умеет: рядом с ними — никак.
		return askNone, "msdos table with logical partitions: use the whole disk: f on " + d.name
	case k == "f" && (st == stFree || st == stDeleted) && !uefi() && d.table == "dos" && f.mbrFree(r.disk) < 1:
		return askNone, "msdos table is full (4 partitions): delete one or use the whole disk"
	case k == "f" && (st == stFree || st == stDeleted) && uefi() && d.table == "dos":
		// В старой таблице MBR — не больше четырёх разделов: рядом с чужими
		// не поместиться. Весь диск — новая таблица GPT.
		return askNone, "old msdos table: use the whole disk: f on " + d.name
	case k == "f" && (st == stFree || st == stDeleted):
		if g := f.around(r.disk, r.seg); g.end-g.start < minLinux {
			return askNone, "too small: magicos needs " + humanSize(minLinux)
		}
		return askLinux, ""
	}
	return askNone, ""
}

// apply — Enter на вопросе: сделать.
func (f *spaceForm) apply() {
	r := f.rows()[f.row]
	d := f.disks[r.disk]
	switch f.ask {
	case askDelete:
		path := d.segs[r.seg].path
		f.unsize(path) // удалённому размер не нужен
		f.deleted[path] = true
		f.cursorTo(path)
	case askRestore:
		delete(f.deleted, d.segs[r.seg].path)
	case askReset:
		f.linux = region{}
	case askLinux:
		f.linux = f.around(r.disk, r.seg)
	case askWipe, askWhole:
		for _, s := range d.segs {
			if s.kind == segPart {
				f.unsize(s.path)
			}
		}
		d = f.disks[r.disk]
		for _, s := range d.segs {
			if s.kind == segPart {
				f.deleted[s.path] = true
			}
		}
		if f.ask == askWhole && len(d.segs) > 0 {
			f.linux = f.around(r.disk, 0)
		}
		f.row = 0
		for i, rr := range f.rows() {
			if rr == (rowRef{r.disk, -1}) {
				f.row = i
			}
		}
	}
}

// --- Вид. ---

// diskListRows — строк в списке дисков: под ним — строка итога.
const diskListRows = panelIn - 3 // цепочка, линия и строка итога

// diskLines — правая часть у disk шириной w.
func (m model) diskLines(w int) []string {
	st := m.st
	line := lipgloss.NewStyle().Foreground(st.Line)
	pic := m.diskPicFits(w)
	lw, cell := w, 0
	if pic {
		cell = m.diskCell()
		lw = w - cell - 1
	}
	out := []string{" " + m.diskSteps()}
	if pic {
		out = append(out, line.Render(strings.Repeat("─", lw)+"┬"+strings.Repeat("─", cell)))
	} else {
		out = append(out, line.Render(strings.Repeat("─", w)))
	}

	left := m.diskList(lw)
	left = append(left, " "+m.diskNote(lw-2))
	var right []string
	if pic {
		right = m.diskPicLines(cell)
	}
	for i := range panelIn - 2 {
		var l, r string
		if i < len(left) {
			l = left[i]
		}
		if !pic {
			out = append(out, l)
			continue
		}
		if i < len(right) {
			r = right[i]
		}
		out = append(out, pad(l, lw)+line.Render("│")+r)
	}
	return out
}

// diskSteps — цепочка шагов пункта disk: space ──▶ layout.
func (m model) diskSteps() string {
	st := m.st
	space, link, layout := st.Gray[3], st.Gray[0], st.Gray[2]
	switch {
	case m.layout.on && m.inside: // space пройден, идёт layout
		space, link = st.Shade(st.Active), st.Shade(st.Active)
		layout = st.SlowBlink(m.now, st.Progress)
	case m.layout.on:
		space, link, layout = st.Shade(st.Active), st.Shade(st.Active), st.Gray[3]
	case m.inside: // идёт выбор места
		space = st.SlowBlink(m.now, st.Progress)
		link = space
	}
	return lipgloss.NewStyle().Foreground(space).Render("space") + m.arrowLink(link) +
		lipgloss.NewStyle().Foreground(layout).Render("layout")
}

// diskList — строки списка шириной w (diskListRows, с прокруткой).
func (m model) diskList(w int) []string {
	st, f := m.st, &m.space
	out := make([]string, diskListRows)
	switch {
	case !f.loaded:
		out[0] = " " + st.Dim.Render("reading disks…")
		return out
	case f.loadErr != "":
		out[0] = " " + st.Error.Render(trunc(theme.GlyphError+" "+f.loadErr, w-2))
		return out
	case len(f.disks) == 0:
		out[0] = " " + st.Dim.Render("no disks found")
		return out
	}
	rows := f.rows()
	first := max(0, min(f.row-diskListRows+1, len(rows)-diskListRows))
	for i := range diskListRows {
		if first+i >= len(rows) {
			break
		}
		out[i] = m.diskRow(rows[first+i], first+i == f.row && m.inside, w)
	}
	return out
}

// segLook — глиф-состояние и описание куска.
func (m model) segLook(r rowRef) (theme.State, string) {
	f := &m.space
	s := f.disks[r.disk].segs[r.seg]
	desc := s.label
	if desc == "" {
		desc = s.ptype
	}
	switch {
	case f.size.on && f.size.path == s.path:
		desc = sizeGB(f.size.low) + "–" + sizeGB(f.size.top)
	case f.probing == s.path:
		desc = "checking…"
	case f.resized[s.path] != resizeOp{} && f.segState(r.disk, r.seg) == stPart:
		desc = "was " + humanSize(f.resized[s.path].from) + " · " + desc
	}
	switch f.segState(r.disk, r.seg) {
	case stLinux:
		return theme.Active, "linux"
	case stDeleted:
		return theme.Off, "will be deleted"
	case stBusy:
		return theme.Busy, "in use · " + desc
	case stFree:
		return theme.Inactive, ""
	}
	return theme.Inactive, desc
}

// segGlyph — глиф куска и его цвет, те же, что у куска на картинке
// (diskCells): раздел — фиолетовый ◉, смонтирован — тёмный фиолетовый ◉,
// свободно — оранжевый ◉, под Linux — зелёный ●, к удалению — красный ×.
func (m model) segGlyph(r rowRef) (theme.State, color.Color) {
	st := m.st
	switch m.space.segState(r.disk, r.seg) {
	case stLinux:
		return theme.Active, st.Active
	case stDeleted:
		return theme.Off, st.Color(theme.Off)
	case stBusy:
		return theme.Busy, st.BusyDeep
	case stFree:
		return theme.Paused, st.Color(theme.Paused)
	}
	return theme.Busy, st.Color(theme.Busy)
}

// diskRow — строка списка шириной w; cur — под курсором.
func (m model) diskRow(r rowRef, cur bool, w int) string {
	st, f := m.st, &m.space
	d := f.disks[r.disk]
	if cur && f.ask != askNone {
		w -= len(askText[f.ask]) + 3 // место под вопрос у строки
	}
	lead := "  "
	if cur {
		lead = st.Cursor.Render(theme.GlyphCursor) + " "
	}
	var text string
	var s theme.State
	if r.seg < 0 {
		size := humanSize(d.size)
		name := d.name + "  " + kindNames[f.kindOf(r.disk)]
		model := trunc(d.model, max(w-4-len(name)-2-len(size)-1, 0))
		text = pad(name+"  "+model, w-4-len(size)) + size
		if cur {
			text = st.Highlight(theme.Inactive).Render(text)
		} else {
			text = st.Selected.Render(text)
		}
		text = theme.GlyphUnfolded + " " + text
	} else {
		seg := d.segs[r.seg]
		var desc string
		s, desc = m.segLook(r)
		name := seg.name
		if seg.kind == segFree {
			name = "free"
		}
		size := m.sizeCell(seg, cur)
		sw := lipgloss.Width(size)
		body := pad(name, 10) + pad(seg.fs, 6) + trunc(desc, max(w-6-16-sw-1, 0))
		body = pad(body, w-6-sw) + size
		style := st.Row
		switch {
		case cur:
			style = st.Highlight(s)
		case seg.kind == segFree && s == theme.Inactive:
			style = st.Dim
		case s == theme.Off:
			style = lipgloss.NewStyle().Foreground(st.Color(theme.Off))
		}
		gs, gc := m.segGlyph(r)
		gst := lipgloss.NewStyle().Foreground(gc)
		if cur {
			gst = gst.Background(st.Tint[s])
		}
		g := gst.Render(theme.Glyph(gs))
		text = "  " + g + style.Render(" "+body)
	}
	l := lead + text
	if cur && f.ask != askNone {
		l += " " + st.Chip(theme.Alert, askText[f.ask])
	}
	return l
}

// diskNote — строка под списком: почему нельзя, место под Linux или
// подсказка.
func (m model) diskNote(w int) string {
	st, f := m.st, &m.space
	switch {
	case f.loadErr != "":
		return "" // ошибка уже в списке, выбирать нечего
	case f.msg != "":
		return st.Error.Render(trunc(theme.GlyphError+" "+f.msg, w))
	case f.size.on:
		return st.Dim.Render(trunc("smaller frees space after it · larger takes free space after it", w))
	case f.linux.ok:
		l := f.linux
		return st.Glyph(theme.Active) + " " + st.Row.Render(trunc("linux: "+humanSize(l.end-l.start)+" on "+f.disks[l.disk].name, w-2))
	}
	return st.Dim.Render(trunc("pick free space for linux: f · resize a partition: f · delete: x", w))
}

// diskHints — подсказки клавиш в пункте disk.
func (m model) diskHints() []theme.KeyHint {
	f := &m.space
	if f.ask != askNone {
		return []theme.KeyHint{{Key: "enter", Do: strings.TrimSuffix(askText[f.ask], "?")}, {Key: "esc", Do: "cancel"}}
	}
	if f.size.on {
		return sizeHints()
	}
	h := []theme.KeyHint{{Key: "↑↓", Do: "move"}, {Key: "f", Do: "use · resize"}, {Key: "x", Do: "delete"}}
	if f.linux.ok {
		h = append(h, theme.KeyHint{Key: "→", Do: "layout"})
	}
	return append(h, theme.KeyHint{Key: "esc", Do: "back"})
}
