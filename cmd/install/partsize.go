package main

import (
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"magicos/internal/theme"
)

// Размер раздела на шаге space: F на разделе. Сначала установщик узнаёт,
// до какого размера раздел можно сжать (resize.go: ntfsresize, resize2fs,
// btrfs — может занять несколько секунд, строка «checking…»), потом у
// строки открывается поле размера, как на шаге layout:
//
//	 ▸ ◉ nvme0n1p2  ntfs  55G–249G            200G▏
//
//   - ↑↓ — на 1G, с Shift — на 10G, цифры — размер числом в гигабайтах,
//     Enter — готово, Esc — вернуть как было.
//   - Меньше — сжать: за разделом появляется свободное место, его можно
//     отдать под Linux (F). Больше — расширить на свободное место сразу за
//     разделом; начало раздела не двигается.
//   - Это только пометка в памяти, как «удалить»: размер меняет установка,
//     перед archinstall. Вернуть — тот же размер, что был (у строки — «was»).
//   - Подтверждения нет: на диске ничего не меняется до «install?».

// resizeOp — пометка «изменить размер»: был и станет, байт.
type resizeOp struct{ from, to uint64 }

// probeMsg — узнали, до какого размера можно сжать раздел path.
type probeMsg struct {
	path string
	min  uint64 // 0 — сжать нельзя (why)
	why  string
}

// probeCmd — узнать минимум раздела s (с его настоящим размером).
func probeCmd(s segment) tea.Cmd {
	return func() tea.Msg {
		low, why := shrinkMin(s)
		return probeMsg{s.path, low, why}
	}
}

// sizeField — поле размера у строки раздела.
type sizeField struct {
	on       bool
	path     string
	val      uint64 // байт, целыми МиБ
	low, top uint64 // можно от и до
	text     []rune // набранное число гигабайт; nil — не набирали
	picked   time.Time
	saved    uint64 // размер до правки: Esc
}

// origSeg — раздел path с его настоящим размером (без пометки).
func (f *spaceForm) origSeg(di, si int) segment {
	s := f.disks[di].segs[si]
	if op, ok := f.resized[s.path]; ok {
		s.end = s.start + op.from
	}
	return s
}

// resizeKey — F на разделе: открыть поле или сначала узнать минимум.
func (m model) resizeKey(r rowRef) (tea.Model, tea.Cmd) {
	f := &m.space
	s := f.origSeg(r.disk, r.seg)
	if why := resizable(s); why != "" {
		f.msg = why
		return m, nil
	}
	if p, ok := f.probes[s.path]; ok {
		f.openSize(r, p)
		return m, nil
	}
	if f.probing != "" {
		return m, nil // уже узнаём
	}
	f.probing = s.path
	return m, probeCmd(s)
}

// probeDone — минимум узнали: поле открывается, если курсор всё ещё на
// этом разделе.
func (m *model) probeDone(msg probeMsg) {
	f := &m.space
	f.probing = ""
	f.probes[msg.path] = msg
	rows := f.rows()
	if !m.inside || m.layout.on || f.row >= len(rows) {
		return
	}
	r := rows[f.row]
	if r.seg >= 0 && f.disks[r.disk].segs[r.seg].path == msg.path {
		f.openSize(r, msg)
	}
}

// openSize — поле размера у строки r: от минимума до свободного места за
// разделом.
func (f *spaceForm) openSize(r rowRef, p probeMsg) {
	d := f.disks[r.disk]
	s := d.segs[r.seg]
	orig := f.origSeg(r.disk, r.seg).size()
	low := p.min
	if low == 0 { // сжать нельзя (занят до краёв) — можно только расширить
		low = orig
	}
	top := s.size()
	if g := growMax(d, r.seg); g > 0 {
		top = g / mib * mib
	}
	top = max(top, orig)
	if low >= top {
		f.msg = p.why
		if f.msg == "" {
			f.msg = s.name + ": no room to change"
		}
		return
	}
	f.size = sizeField{on: true, path: s.path, val: s.size(), low: low, top: top, picked: time.Now(), saved: s.size()}
}

// sizeKey — клавиша, пока открыто поле размера.
func (m model) sizeKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	f := &m.space
	z := &f.size
	var step int64
	switch k := theme.Key(msg); k {
	case "esc":
		f.size = sizeField{}
		return m, nil
	case "enter":
		if z.text != nil {
			if f.msg = z.setTyped(); f.msg != "" {
				return m, nil
			}
		}
		f.setSize(z.path, z.val)
		f.size = sizeField{}
		m.syncDisk()
		return m, nil
	case "up":
		step = 1
	case "down":
		step = -1
	case "shift+up":
		step = 10
	case "shift+down":
		step = -10
	case "backspace":
		if z.text == nil {
			z.text = []rune(strconv.FormatUint(z.val>>30, 10))
		}
		z.text = z.text[:max(len(z.text)-1, 0)]
		return m, nil
	default:
		if len(msg.Text) == 1 && strings.ContainsAny(msg.Text, "0123456789.,") {
			if z.text == nil {
				z.text = []rune{}
			}
			if len(z.text) < 7 {
				z.text = append(z.text, []rune(msg.Text)...)
			}
		}
		return m, nil
	}
	f.msg = ""
	if z.text != nil {
		if f.msg = z.setTyped(); f.msg != "" {
			return m, nil
		}
		z.text = nil
	}
	// Шаг — до ровных гигабайт, в пределах поля.
	g := int64(z.val >> 30)
	if step < 0 && z.val%(1<<30) != 0 {
		g++
	}
	z.val = clampSize(uint64(max(g+step, 0))<<30, z.low, z.top)
	return m, nil
}

// clampSize — v в пределах [low, top].
func clampSize(v, low, top uint64) uint64 { return min(max(v, low), top) }

// setTyped — размер из набранного числа гигабайт; вне пределов — почему.
func (z *sizeField) setTyped() string {
	s := strings.ReplaceAll(strings.TrimSpace(string(z.text)), ",", ".")
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || v < 0 {
		return "size: a number of gigabytes"
	}
	b := uint64(v*(1<<30)) / mib * mib
	if b < z.low || b > z.top {
		return "size: " + sizeGB(z.low) + "–" + sizeGB(z.top)
	}
	z.val, z.text = b, nil
	return ""
}

// sizeGB — размер коротко, вверх или вниз до знака: 55G, 1.8T.
func sizeGB(b uint64) string { return sizeText(int64(b / mib)) }

// setSize — пометка: раздел path — размера size. Тот же, что был, —
// пометка снимается. Свободные места пересчитываются, курсор остаётся на
// разделе; место под Linux на этом диске сбрасывается — оно могло
// измениться.
func (f *spaceForm) setSize(path string, size uint64) {
	for di := range f.disks {
		d := &f.disks[di]
		si := d.seg(path)
		if si < 0 {
			continue
		}
		orig := f.origSeg(di, si).size()
		if size == d.segs[si].size() {
			return
		}
		if size == orig {
			delete(f.resized, path)
		} else {
			f.resized[path] = resizeOp{orig, size}
		}
		d.segs[si].end = d.segs[si].start + size
		d.refree()
		if f.linux.ok && f.linux.disk == di {
			f.linux = region{}
		}
		f.cursorTo(path)
		return
	}
}

// unsize — снять пометку «изменить размер» (раздел удаляют или весь диск
// размечают заново).
func (f *spaceForm) unsize(path string) {
	if op, ok := f.resized[path]; ok {
		f.setSize(path, op.from)
	}
}

// cursorTo — курсор на строку раздела path.
func (f *spaceForm) cursorTo(path string) {
	for i, r := range f.rows() {
		if r.seg >= 0 && f.disks[r.disk].segs[r.seg].path == path {
			f.row = i
			return
		}
	}
}

// --- Вид. ---

// sizeCell — размер в строке раздела: в поле — мигает или набирается.
func (m model) sizeCell(s segment, cur bool) string {
	st, z := m.st, &m.space.size
	if !cur || !z.on || z.path != s.path {
		return humanSize(s.size())
	}
	blink := lipgloss.NewStyle().Foreground(st.Blink(m.now, z.picked)).Background(st.Tint[theme.Inactive])
	if z.text != nil {
		return st.Highlight(theme.Inactive).Render(string(z.text)) + blink.Render(theme.GlyphCaret) + "G"
	}
	return blink.Render(sizeGB(z.val))
}

// sizeHints — подсказки, пока открыто поле размера.
func sizeHints() []theme.KeyHint {
	return []theme.KeyHint{{Key: "↑↓", Do: "1G"}, {Key: "shift ↑↓", Do: "10G"}, {Key: "0-9", Do: "type"},
		{Key: "enter", Do: "done"}, {Key: "esc", Do: "undo"}}
}
