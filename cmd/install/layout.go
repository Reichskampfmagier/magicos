package main

import (
	"bufio"
	"image/color"
	"os"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"magicos/internal/theme"
)

// Пункт disk, второй шаг — layout: как поделить место под Linux. Справа:
//
//	 space ──▶ layout
//	──────────────────────────────────────────
//	 ▸ ● /          100G
//	   ● /home      392G  auto
//	   ● swap         8G
//	   ○ free         0B
//
//	   ● filesystem  ext4   classic · recommended
//	   ● encryption  on     luks
//	       ● passphrase  ••••••
//	       ● repeat      ••••••  match
//	 512G on nvme0n1
//
// Строки — разделы будущей системы и место, которое останется свободным
// (на шаге space его не оставить: место под Linux берётся целиком), под
// ними — файловая система (fs.go) и шифрование (crypt.go). Выбор — на
// Enter везде, где не нужно подтверждения; ←→ — шаги space ⇄ layout.
//   - Enter на размере — менять, как поле табло в clock: ↑↓ — на 1G, с
//     Shift — на 10G, цифры — размер числом в гигабайтах (первая заменяет
//     старый), Enter — готово, Esc — вернуть как было.
//   - Сумма всегда равна месту под Linux. Что строка взяла или отдала,
//     поровну делят обязательные разделы (/ и /home), которые ещё не
//     трогали (подпись auto). Если таких нет — берётся из свободного и
//     отдаётся в свободное.
//   - R — «reset?», Enter — всё как по умолчанию: / 100G, swap 4–8G (по
//     объёму памяти), /home — остальное, свободного нет.
//   - ←, Esc и Backspace — назад, к шагу space.
//
// Размеры — в мебибайтах: так их удобно делить и выравнивать.

// part — строка шага layout.
type part int

const (
	partRoot part = iota
	partHome
	partSwap
	partFree
	nParts
)

var partNames = [nParts]string{"/", "/home", "swap", "free"}

const (
	gib         = 1024 // мебибайт в гибибайте
	rootDefault = 100 * gib
	swapLow     = 4 * gib
	swapHigh    = 8 * gib
	bootSize    = 1 * gib // раздел /boot — всегда свой, первым в месте под Linux
)

// sizeMin — меньше нельзя; mustHave — обязательный раздел: делит
// освободившееся место, пока его не трогали.
var (
	sizeMin  = [nParts]int64{12 * gib, 1 * gib, 0, 0}
	mustHave = [nParts]bool{true, true, false, false}
)

// layoutForm — шаг layout пункта disk.
type layoutForm struct {
	on      bool   // открыт шаг layout (иначе — space)
	region  region // место под Linux, для которого посчитаны размеры
	total   int64  // его размер, МиБ
	size    [nParts]int64
	touched [nParts]bool // размер задан руками
	row     int          // строка под курсором: размеры, потом шифрование
	edit    bool         // меняется размер строки row
	text    []rune       // набранное число; nil — не набирали
	picked  time.Time    // когда открыли поле: от этого мигает место ввода
	ask     bool         // «reset?»
	msg     string       // почему не вышло; "" — нет

	visited bool // из шага layout вышли: разметку посмотрели — только тогда disk готов

	// Старая таблица MBR рядом с другими разделами (boot.go): / один на всё,
	// /home внутри; bootless — и /boot внутри / (одно свободное место).
	compact, bootless bool
	how               string // подпись строки /boot: загрузчик и dual boot

	saved        [nParts]int64 // размеры до правки: Esc возвращает
	savedTouched [nParts]bool

	fs     fsKind // файловая система (fs.go)
	fsMenu bool   // открыт список файловых систем
	fsRow  fsKind // строка под курсором в нём

	// Шифрование (crypt.go).
	crypt   bool      // включено
	pass    [2][]rune // пароль и повтор
	typing  bool      // печатается пароль (строка — row)
	from    string    // чей пароль переписан из пункта user; "" — свой
	menu    bool      // открыт список пользователей
	menuRow int
}

// ramMiB — объём памяти; тесты подменяют.
var ramMiB = func() int64 {
	f, err := os.Open("/proc/meminfo")
	if err != nil {
		return 0
	}
	defer f.Close()
	s := bufio.NewScanner(f)
	for s.Scan() {
		if v, ok := strings.CutPrefix(s.Text(), "MemTotal:"); ok {
			kb, _ := strconv.ParseInt(strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(v), "kB")), 10, 64)
			return kb / 1024
		}
	}
	return 0
}

// reset — размеры по умолчанию для места total МиБ.
func (f *layoutForm) reset(total int64) {
	f.total, f.touched, f.edit, f.ask, f.msg = total, [nParts]bool{}, false, false, ""
	swap := min(max(ramMiB(), swapLow), swapHigh, total/8)
	if !uefi() {
		swap = 0 // в MBR без UEFI — не больше трёх разделов: swap — zram
	}
	rest := total - swap
	root := int64(rootDefault)
	if rest-root < 20*gib { // места мало — / и /home пополам
		root = max(rest/2, sizeMin[partRoot])
	}
	root = min(root, rest-sizeMin[partHome])
	f.size = [nParts]int64{root, rest - root, swap, 0}
	if f.oneRoot() { // у btrfs (и в компактной разметке) место / — у /home
		f.size = [nParts]int64{0, rest, swap, 0}
	}
}

// oneRoot — / и /home делят один раздел: btrfs (подтома) или компактная
// разметка MBR (/home — просто папка в /).
func (f *layoutForm) oneRoot() bool { return f.fs == fsBtrfs || f.compact }

// bootMiB — сколько места у /boot: 0 — он внутри /.
func (f *layoutForm) bootMiB() int64 {
	if f.bootless {
		return 0
	}
	return bootSize
}

// open — открыть шаг для места под Linux r с загрузчиком p: размеры — по
// умолчанию, если место или разметка другие, чем в прошлый раз.
func (f *layoutForm) open(r region, p bootPlan, how string) {
	f.on, f.how = true, how
	if r != f.region || p.compact != f.compact || p.bootless != f.bootless {
		f.region, f.visited = r, false
		f.compact, f.bootless = p.compact, p.bootless
		if f.bootless && f.crypt { // /boot внутри / — шифровать нельзя
			f.crypt = false
			f.wipePass()
		}
		f.row = 0
		f.reset(int64((r.end-r.start)>>20) - f.bootMiB()) // /boot — до разделов строк
	}
}

// pool — кто делит место за строку i: обязательные, которые не трогали.
func (f *layoutForm) pool(i part) []part {
	var out []part
	for j := range nParts {
		if j != i && mustHave[j] && !f.touched[j] && (j != partRoot || !f.oneRoot()) {
			out = append(out, j)
		}
	}
	return out
}

// take — забрать need МиБ у строк from поровну (сколько у кого есть сверх
// наименьшего); сколько забрано.
func (f *layoutForm) take(from []part, need int64) int64 {
	got := int64(0)
	for need > got {
		var spare []part
		for _, j := range from {
			if f.size[j] > f.minOf(j) {
				spare = append(spare, j)
			}
		}
		if len(spare) == 0 {
			break
		}
		share := max((need-got)/int64(len(spare)), 1)
		for _, j := range spare {
			d := min(share, f.size[j]-f.minOf(j), need-got)
			f.size[j] -= d
			got += d
		}
	}
	return got
}

// give — отдать n МиБ строкам to поровну (остаток — первой).
func (f *layoutForm) give(to []part, n int64) {
	share := n / int64(len(to))
	for _, j := range to {
		f.size[j] += share
	}
	f.size[to[0]] += n - share*int64(len(to))
}

// resize — строке i размер want МиБ; разница — у остальных (см. выше).
// Если не вышло — почему.
func (f *layoutForm) resize(i part, want int64) string {
	want = max(want, f.minOf(i))
	old := f.size[i]
	pool := f.pool(i)
	switch {
	case want > old:
		need := want - old
		got := f.take(pool, need)
		if got < need && i != partFree {
			got += f.take([]part{partFree}, need-got)
		}
		if got == 0 {
			return "no space left: shrink something first"
		}
		f.size[i] += got
	case want < old:
		switch {
		case len(pool) > 0:
			f.give(pool, old-want)
		case i != partFree:
			f.size[partFree] += old - want
		default:
			return "every size is set: grow a partition instead"
		}
		f.size[i] = want
	}
	f.touched[i] = true
	return ""
}

// sizeText — размер МиБ коротко: 100G, 512M.
func sizeText(mib int64) string {
	if mib%gib == 0 && mib < 1024*gib {
		return strconv.FormatInt(mib/gib, 10) + "G" // ровные гигабайты — без «.0»
	}
	return humanSize(uint64(mib) << 20)
}

// --- Клавиши. ---

// layoutKey — клавиша в шаге layout (вне полей ввода).
func (m model) layoutKey(k string) (tea.Model, tea.Cmd) {
	f := &m.layout
	if f.ask {
		switch k {
		case "r":
			return m, nil // повторная клавиша ничего не меняет
		case "enter":
			f.reset(f.total)
		}
		f.ask = false
		return m, nil
	}
	f.msg = ""
	switch {
	case f.menu:
		return m.cryptKey(k)
	case f.fsMenu:
		return m.fsKey(k)
	}
	switch k {
	case "esc", "left":
		f.on, f.visited = false, true // назад, к space: разметку посмотрели
		m.syncDisk()
		return m, nil
	case "up", "k":
		f.row = max(f.row-1, 0)
		return m, nil
	case "down", "j":
		f.row = min(f.row+1, f.nRows()-1)
		return m, nil
	}
	switch {
	case f.row == rowFS:
		return m.fsRowKey(k)
	case f.row >= rowCrypt:
		return m.cryptKey(k)
	}
	i := part(f.row)
	switch k {
	case "enter":
		if i == partRoot && f.fs == fsBtrfs {
			f.msg = "btrfs: / shares space with /home"
			break
		}
		if i == partRoot && f.compact {
			f.msg = "msdos table: /home lives inside /"
			break
		}
		if i == partSwap && !uefi() {
			f.msg = "without uefi swap lives in memory: zram"
			break
		}
		f.edit, f.picked, f.text = true, time.Now(), nil
		f.saved, f.savedTouched = f.size, f.touched
	case "r":
		f.ask = true
	}
	return m, nil
}

// layoutEdit — клавиша, пока меняется размер (как поле табло в clock):
// ↑↓ — на 1G (с Shift — на 10G) сразу, цифры — новый размер числом
// (первая заменяет старый), Enter — готово, Esc — вернуть как было.
// Пока печатается пароль — cryptType.
func (m model) layoutEdit(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	f := &m.layout
	if f.typing {
		return m.cryptType(msg)
	}
	i := part(f.row)
	step := int64(0)
	switch k := theme.Key(msg); k {
	case "esc":
		f.size, f.touched, f.edit, f.text = f.saved, f.savedTouched, false, nil
		return m, nil
	case "enter":
		f.edit = false
		if f.text != nil {
			f.msg = f.setTyped(i)
		}
		f.text = nil
		return m, nil
	case "up":
		step = gib
	case "down":
		step = -gib
	case "shift+up":
		step = 10 * gib
	case "shift+down":
		step = -10 * gib
	case "backspace":
		if f.text == nil {
			f.text = []rune(strconv.FormatInt(f.size[i]/gib, 10))
		}
		f.text = f.text[:max(len(f.text)-1, 0)]
		return m, nil
	default:
		if len(msg.Text) == 1 && strings.ContainsAny(msg.Text, "0123456789.,") {
			if f.text == nil {
				f.text = []rune{}
			}
			if len(f.text) < 7 {
				f.text = append(f.text, []rune(msg.Text)...)
			}
		}
		return m, nil
	}
	if f.text != nil { // сначала — набранное
		if f.msg = f.setTyped(i); f.msg != "" {
			return m, nil
		}
		f.text = nil
	}
	// Шаг — до ровных гигабайт: 99.6G → 100G → 101G.
	cur := f.size[i]
	want := (cur/gib + step/gib) * gib
	if step < 0 {
		want = ((cur+gib-1)/gib + step/gib) * gib
	}
	f.msg = f.resize(i, max(want, 0))
	return m, nil
}

// setTyped — размер строки i из набранного числа гигабайт.
func (f *layoutForm) setTyped(i part) string {
	s := strings.ReplaceAll(strings.TrimSpace(string(f.text)), ",", ".")
	if s == "" {
		s = "0" // пустое поле — ноль: убрать строку (swap, free)
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || v < 0 {
		return "size: a number of gigabytes"
	}
	return f.resize(i, int64(v*gib))
}

// --- Вид. ---

// layoutLines — правая часть у disk на шаге layout шириной w. Не влезает —
// без пустых строк.
func (m model) layoutLines(w int) []string {
	st := m.st
	line := lipgloss.NewStyle().Foreground(st.Line)
	if m.monoFits(w) { // справа — монолит, отгорожен линией
		cell := m.monoCell()
		lw := w - cell - 1
		left := m.layoutList(lw)
		right := m.monoLines(cell)
		out := []string{" " + m.diskSteps(), line.Render(strings.Repeat("─", lw) + "┬" + strings.Repeat("─", cell))}
		for i := range panelIn - 2 {
			var l, r string
			if i+2 < len(left) {
				l = left[i+2]
			}
			if i < len(right) {
				r = right[i]
			}
			sep := "│"
			if strings.HasPrefix(ansi.Strip(l), "─") {
				sep = "┤" // линия списка упирается в линию ячейки
			}
			out = append(out, pad(l, lw)+line.Render(sep)+r)
		}
		return out
	}
	return m.layoutList(w)
}

// layoutList — цепочка шагов, линия и список шириной w.
func (m model) layoutList(w int) []string {
	st, f := m.st, &m.layout
	line := lipgloss.NewStyle().Foreground(st.Line)
	out := []string{" " + m.diskSteps(), line.Render(strings.Repeat("─", w))}
	out = append(out, m.bootRow(w))
	for i := range nParts {
		out = append(out, m.partRow(i, w))
	}
	out = append(out, line.Render(strings.Repeat("─", w))) // размеры | файловая система и шифрование
	out = append(out, m.fsLines(w)...)
	if !f.fsMenu {
		out = append(out, m.cryptLines(w)...)
	}
	if !f.menu && !f.fsMenu {
		out = append(out, "", " "+m.layoutNote(w-2))
	}
	for i := len(out) - 1; len(out) > panelIn && i > 1; i-- {
		if out[i] == "" {
			out = append(out[:i], out[i+1:]...)
		}
	}
	if len(out) > panelIn && f.msg == "" && !f.menu && !f.fsMenu {
		out = out[:len(out)-1] // всё равно не влезает — без подписи «512G on …»
	}
	if len(out) > panelIn {
		out = append(out[:2], out[3:]...) // и без справочной строки /boot
	}
	return out
}

// bootRow — строка раздела /boot: серая, без правки, курсор её обходит.
// UEFI — раздел EFI и systemd-boot, старый BIOS — GRUB.
func (m model) bootRow(w int) string {
	st := m.st
	f := &m.layout
	how, size := f.how, sizeText(bootSize)
	if f.bootless {
		how, size = "inside / · "+how, "—"
	}
	body := pad("/boot", 8) + strings.Repeat(" ", max(7-lipgloss.Width(size), 0)) + size
	return "  " + st.Glyph(theme.Inactive) + " " + st.Header.Render(body) + "  " + st.Dim.Render(trunc(how, max(w-22, 0)))
}

// layoutRow — строка списка шириной w: курсор, отступ in (у вложенных
// строк), глиф состояния s цвета gc, текст body, подпись note стилем ns,
// вопрос ask у строки.
func (m model) layoutRow(cur bool, in int, s theme.State, gc color.Color, body, note string, ns lipgloss.Style, ask string, w int) string {
	st := m.st
	cur = cur && m.inside
	lead := "  "
	if cur {
		lead = st.Cursor.Render(theme.GlyphCursor) + " "
	}
	lead += strings.Repeat(" ", in)
	gst := lipgloss.NewStyle().Foreground(gc)
	text := st.Row.Render(" "+body+"  ") + ns.Render(note)
	if cur {
		gst = gst.Background(st.Tint[theme.Inactive])
		rw := w - 4 - in
		if ask != "" {
			rw -= len(ask) + 3 // место под вопрос у строки
		}
		hl := st.Highlight(theme.Inactive)
		text = hl.Render(" "+body+"  ") + ns.Background(st.Tint[theme.Inactive]).Render(note) +
			hl.Render(strings.Repeat(" ", max(rw-lipgloss.Width(" "+body+"  "+note), 0)))
	}
	l := lead + gst.Render(theme.Glyph(s)) + text
	if cur && ask != "" {
		l += " " + st.Chip(theme.Alert, ask)
	}
	return l
}

// partRow — строка размера i шириной w.
func (m model) partRow(i part, w int) string {
	st, f := m.st, &m.layout
	cur := int(i) == f.row
	s, gc := theme.Active, st.Active
	if f.size[i] == 0 && !(i == partRoot && f.oneRoot()) { // / есть, просто без своего места
		s, gc = theme.Inactive, st.Color(theme.Inactive)
	} else if i == partFree {
		s, gc = theme.Paused, st.Color(theme.Paused)
	}
	size := sizeText(f.size[i])
	if i == partRoot && f.oneRoot() {
		size = "—"
	}
	if cur && f.edit && m.inside {
		// Меняется: число гаснет раз в секунду; набранное — с местом ввода.
		blink := lipgloss.NewStyle().Foreground(st.Blink(m.now, f.picked)).Background(st.Tint[theme.Inactive])
		if f.text != nil {
			size = st.Highlight(theme.Inactive).Render(string(f.text)) + blink.Render(theme.GlyphCaret) + "G"
		} else {
			size = blink.Render(size)
		}
	}
	body := pad(partNames[i], 8) + strings.Repeat(" ", max(7-lipgloss.Width(size), 0)) + size
	note := ""
	switch {
	case i == partRoot && f.fs == fsBtrfs:
		note = "shares /home (btrfs)"
	case i == partRoot && f.compact:
		note = "shares /home (msdos table)"
	case mustHave[i] && !f.touched[i]:
		note = "auto"
	case i == partSwap && !uefi():
		note = "zram · no swap partition without uefi"
	case i == partSwap && f.size[i] == 0:
		note = "zram only"
	case i == partSwap:
		note = "+ zram"
	}
	ask := ""
	if cur && f.ask {
		ask = "reset?"
	}
	return m.layoutRow(cur, 0, s, gc, body, note, st.Dim, ask, w)
}

// layoutNote — строка под списком: почему нельзя или где место.
func (m model) layoutNote(w int) string {
	st, f := m.st, &m.layout
	if f.msg != "" {
		return st.Error.Render(trunc(theme.GlyphError+" "+f.msg, w))
	}
	d := m.space.disks[f.region.disk]
	return st.Dim.Render(trunc(sizeText(f.total)+" on "+d.name, w))
}

// layoutHints — подсказки клавиш на шаге layout.
func (m model) layoutHints() []theme.KeyHint {
	f := &m.layout
	switch {
	case f.ask:
		return []theme.KeyHint{{Key: "enter", Do: "reset"}, {Key: "esc", Do: "cancel"}}
	case f.edit:
		return []theme.KeyHint{{Key: "↑↓", Do: "1G"}, {Key: "shift ↑↓", Do: "10G"}, {Key: "0-9", Do: "type"},
			{Key: "enter", Do: "done"}, {Key: "esc", Do: "undo"}}
	case f.fsMenu || f.row == rowFS:
		return m.fsHints()
	case f.row >= rowCrypt:
		return m.cryptHints()
	}
	return []theme.KeyHint{{Key: "↑↓", Do: "move"}, {Key: "enter", Do: "change size"}, {Key: "r", Do: "reset"}, {Key: "← esc", Do: "space"}}
}
