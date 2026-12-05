package main

import (
	"image/color"
	"regexp"
	"strings"
	"time"
	"unicode"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"magicos/internal/theme"
)

// Пункт user — учётная запись в три шага: имя, пароль, повтор. Справа:
//
//	 name ──▶ password ──▶ repeat
//	──────────────────────────────────────────┬──────────────
//	                                           │
//	 ┌───────────────────────────┬────────┐    │    замок:
//	 │ password  ********▏        │ ○ caps │    │    пять дисков —
//	 └───────────────────────────┴────────┘    │    сложность
//	 strength  good · add symbols              │    пароля
//	                                           │
//	 ! passwords do not match                  │
//
//   - Сверху — цепочка шагов, как в powermenu, отгорожена линией:
//     пройденный шаг и линия к нему — тёмно-зелёные; текущий шаг и линия
//     от него к следующему спокойно мигают оранжевым (идёт ввод);
//     пропущенный (пуст или с ошибкой, а курсор ушёл дальше) — оранжевый
//     ровно; с ошибкой — коралловый; впереди — серые.
//   - Поле — одно, текущего шага: как поле пароля в neugier-guard, в
//     рамке, справа — Caps Lock.
//   - Под полем — подсказка шага; у пароля — сложность словом и совет.
//   - Справа, за линией, — значок кодового замка (lock.go): пять дисков
//     показывают сложность пароля.
//
// Enter проверяет шаг и ведёт к следующему, на последнем — проверяет всё
// и добавляет пользователя в список, форма пустеет для следующего. Esc
// (и Backspace в пустом поле) — шаг назад, с первого шага — к пунктам;
// набранное остаётся. Tab — в список пользователей и обратно: там ↑/↓,
// F — администратор или обычный, X → Enter — удалить. Первый
// пользователь — администратор; последнего администратора разжаловать
// нельзя, а удалили его — администратором становится первый. Буквы в поле — просто буквы. Пользователь будет в
// группе wheel (sudo), вход root закрыт — это делает установка (этап 9).
// Пароль живёт только в памяти и затирается при выходе.

// userField — шаг формы.
type userField int

const (
	fieldName userField = iota
	fieldPass
	fieldRepeat
	nUserFields
)

var userLabels = [nUserFields]string{"name", "password", "repeat"}

// userNotes — подсказка под полем шага (у пароля — сложность).
var userNotes = [nUserFields]string{
	"login name: a-z, 0-9, - and _",
	"",
	"type the password again",
}

// Ограничения: имя — как у useradd по умолчанию, пароль — разумный предел.
const (
	nameMax = 32
	passMax = 128
)

// userName — имя пользователя: строчная латинская буква или _, дальше ещё
// цифры и -. Как требует useradd (NAME_REGEX по умолчанию).
var userName = regexp.MustCompile(`^[a-z_][a-z0-9_-]*$`)

// reserved — имена, которые уже заняты системными пользователями Arch.
var reserved = map[string]bool{
	"root": true, "bin": true, "daemon": true, "mail": true, "ftp": true, "http": true,
	"nobody": true, "dbus": true, "polkitd": true, "rtkit": true, "git": true,
	"uuidd": true, "dnsmasq": true, "avahi": true, "colord": true, "alpm": true,
	"tss": true, "usbmux": true, "geoclue": true, "flatpak": true,
}

// userForm — шаги пункта user.
type userForm struct {
	text   [nUserFields][]rune
	sel    userField // шаг под курсором
	picked time.Time // когда выбрали шаг: от этого мигает место ввода
	err    string    // почему не пустили дальше; "" — всё хорошо
	errAt  userField // у какого шага ошибка
	caps   bool      // Caps Lock включён (видно по набранной букве)

	// Созданные пользователи — блок под полем. Первый — администратор.
	accounts []account
	inList   bool // курсор в списке пользователей, а не в поле
	row      int  // пользователь под курсором
	ask      bool // у пользователя под курсором стоит «delete?»
}

// account — созданный пользователь.
type account struct {
	name  string
	pass  []rune
	admin bool // в группе wheel: sudo
}

// admins — сколько администраторов среди созданных.
func (f *userForm) admins() int {
	n := 0
	for _, a := range f.accounts {
		if a.admin {
			n++
		}
	}
	return n
}

// names — имена созданных пользователей через запятую.
func (f *userForm) names() string {
	var n []string
	for _, a := range f.accounts {
		n = append(n, a.name)
	}
	return strings.Join(n, ", ")
}

// clearForm — пустая форма для следующего пользователя.
func (f *userForm) clearForm(now time.Time) {
	f.wipeText()
	f.text[fieldName] = nil
	f.err = ""
	f.pick(fieldName, now)
}

// name — имя пользователя.
func (f *userForm) name() string { return string(f.text[fieldName]) }

// matches — повтор совпал с паролем (и пароль не пуст).
func (f *userForm) matches() bool {
	return len(f.text[fieldPass]) > 0 && string(f.text[fieldPass]) == string(f.text[fieldRepeat])
}

// checkStep — что не так с шагом i; "" — всё хорошо.
func (f *userForm) checkStep(i userField) string {
	switch i {
	case fieldName:
		n := f.name()
		switch {
		case n == "":
			return "name is empty"
		case !userName.MatchString(n):
			return "name: a-z, 0-9, - and _, starts with a letter"
		case reserved[n] || strings.HasPrefix(n, "systemd-"):
			return "name " + n + " is taken by the system"
		}
		for _, a := range f.accounts {
			if a.name == n {
				return "name " + n + " is already added"
			}
		}
	case fieldPass:
		if len(f.text[fieldPass]) == 0 {
			return "password is empty"
		}
	case fieldRepeat:
		if !f.matches() {
			return "passwords do not match"
		}
	}
	return ""
}

// check — первый шаг с ошибкой и сама ошибка; "" — всё хорошо.
func (f *userForm) check() (userField, string) {
	for i := range nUserFields {
		if e := f.checkStep(i); e != "" {
			return i, e
		}
	}
	return 0, ""
}

// wipeText затирает пароли в полях.
func (f *userForm) wipeText() {
	for _, i := range []userField{fieldPass, fieldRepeat} {
		clear(f.text[i])
		f.text[i] = nil
	}
}

// wipe затирает в памяти все пароли: в полях и у созданных пользователей.
func (f *userForm) wipe() {
	f.wipeText()
	for i := range f.accounts {
		clear(f.accounts[i].pass)
		f.accounts[i].pass = nil
	}
}

// pick ставит курсор на шаг i: место ввода сразу гаснет — видно, куда
// перешёл ввод.
func (f *userForm) pick(i userField, now time.Time) {
	f.sel, f.picked = i, now
}

// noteCaps — по набранной букве видно, включён ли Caps Lock: заглавная
// без Shift или строчная с Shift.
func (f *userForm) noteCaps(msg tea.KeyPressMsg) {
	if msg.Mod.Contains(tea.ModCapsLock) {
		f.caps = true
		return
	}
	r := []rune(msg.Text)
	if len(r) != 1 || unicode.ToUpper(r[0]) == unicode.ToLower(r[0]) {
		return
	}
	f.caps = unicode.IsUpper(r[0]) != msg.Mod.Contains(tea.ModShift)
}

// syncUsers — пункт user настроен, когда создан хотя бы один пользователь;
// значение — их имена.
func (m *model) syncUsers() {
	m.done[itemUser], m.value[itemUser] = len(m.user.accounts) > 0, m.user.names()
}

// userKey — клавиша в форме user.
func (m model) userKey(msg tea.KeyPressMsg, k string) (tea.Model, tea.Cmd) {
	f := &m.user
	if f.inList {
		if k == "backspace" {
			k = "esc" // в списке не поле: Backspace — то же, что Esc
		}
		return m.listKey(k)
	}
	switch k {
	case "tab":
		if len(f.accounts) > 0 { // к списку пользователей
			f.inList, f.row, f.err = true, min(f.row, len(f.accounts)-1), ""
		}
		return m, nil
	case "esc":
		m = m.stepBack()
		return m, nil
	case "backspace", "ctrl+backspace", "alt+backspace":
		if len(f.text[f.sel]) == 0 { // поле пусто — Backspace отменяет шаг, как Esc
			m = m.stepBack()
			return m, nil
		}
	case "enter":
		if f.err = f.checkStep(f.sel); f.err != "" {
			f.errAt = f.sel
			return m, nil
		}
		if f.sel < nUserFields-1 {
			f.pick(f.sel+1, time.Now())
			return m, nil
		}
		if at, e := f.check(); e != "" { // раньше что-то поменяли
			f.err, f.errAt = e, at
			f.pick(at, time.Now())
			return m, nil
		}
		// Первый пользователь — администратор, следующие — обычные
		// (F в списке меняет).
		f.accounts = append(f.accounts, account{
			name: f.name(), pass: append([]rune(nil), f.text[fieldPass]...), admin: len(f.accounts) == 0,
		})
		f.row = len(f.accounts) - 1
		f.clearForm(time.Now()) // форма пуста — можно добавить ещё одного
		m.syncUsers()
		return m, nil
	}
	limit := passMax
	if f.sel == fieldName {
		limit = nameMax
	}
	if t, ok := theme.EditText(msg, f.text[f.sel], limit); ok {
		f.text[f.sel], f.err = t, ""
		f.noteCaps(msg)
	}
	return m, nil
}

// stepBack — Esc в форме: шаг назад (набранное остаётся); с первого шага —
// к пунктам.
func (m model) stepBack() model {
	f := &m.user
	f.err = ""
	if f.sel == fieldName {
		m.inside = false
		return m
	}
	f.pick(f.sel-1, time.Now())
	return m
}

// listKey — клавиша в списке пользователей: ↑/↓ — по списку, F —
// администратор или обычный, X — «delete?», Enter — подтвердить; Tab — к
// форме; Esc снимает вопрос, без вопроса — к пунктам.
func (m model) listKey(k string) (tea.Model, tea.Cmd) {
	f := &m.user
	if f.ask {
		switch k {
		case "x":
			return m, nil // повторное X ничего не меняет
		case "enter":
			clear(f.accounts[f.row].pass)
			f.accounts = append(f.accounts[:f.row], f.accounts[f.row+1:]...)
			if len(f.accounts) > 0 && f.admins() == 0 {
				f.accounts[0].admin = true // без администратора нельзя: sudo — у первого
			}
			f.row = min(f.row, len(f.accounts)-1)
			if len(f.accounts) == 0 {
				f.inList, f.row = false, 0
				f.pick(fieldName, time.Now())
			}
			m.syncUsers()
		}
		f.ask = false
		return m, nil
	}
	f.err = ""
	switch k {
	case "esc":
		m.inside = false
	case "tab":
		f.inList = false
		f.pick(f.sel, time.Now())
	case "up":
		f.row = max(f.row-1, 0)
	case "down":
		f.row = min(f.row+1, len(f.accounts)-1)
	case "x":
		f.ask = true
	case "f":
		a := &f.accounts[f.row]
		if a.admin && f.admins() == 1 {
			f.err, f.errAt = a.name+" is the only admin", nUserFields
			return m, nil
		}
		a.admin = !a.admin
	}
	return m, nil
}

// usersRows — строк в блоке пользователей.
const usersRows = 4

// userLines — правая часть у user шириной w: цепочка шагов, под линией —
// поле, подсказка и ошибка, ниже за линией — созданные пользователи;
// справа за линией — замок.
func (m model) userLines(w int) []string {
	st := m.st
	line := lipgloss.NewStyle().Foreground(st.Line)
	lock := m.lockFits(w)
	lw, cell := w, 0
	if lock {
		cell = m.lockCell()
		lw = w - cell - 1
	}
	errLine := ""
	if f := m.user; f.err != "" {
		errLine = " " + st.Error.Render(trunc(theme.GlyphError+" "+f.err, lw-2))
	}
	left := m.fieldBox(lw - 2)
	left = append(left, " "+m.userNote(lw-2, !lock), errLine)
	sep := line.Render("─") + st.Header.Render(" users ") + line.Render(strings.Repeat("─", max(lw-8, 0)))
	left = append(left, sep)
	left = append(left, m.usersBlock(lw)...)

	out := []string{" " + m.stepsLine()}
	if !lock {
		left[len(left)-usersRows-1] += line.Render(strings.Repeat("─", w-lw)) // линия — во всю ширину
		return append(append(out, line.Render(strings.Repeat("─", w))), left...)
	}
	out = append(out, line.Render(strings.Repeat("─", lw)+"┬"+strings.Repeat("─", cell)))
	pic := m.lockLines()
	const top = 1 // воздух над замком; под ним — пустая строка и подпись
	for i := range panelIn - 2 {
		var l, r string
		if i < len(left) {
			l = left[i]
		}
		if j := i - top; j >= 0 && j < len(pic) {
			r = strings.Repeat(" ", lockPad) + pic[j]
		}
		if i == top+lockRows+1 {
			r = m.lockLabel(cell)
		}
		joint := "│"
		if i == len(left)-usersRows-1 {
			joint = "┤" // линия над пользователями упирается в ячейку замка
		}
		out = append(out, pad(l, lw)+line.Render(joint)+r)
	}
	return out
}

// usersBlock — созданные пользователи: usersRows строк шириной w. Первый
// — администратор (sudo). Курсор в списке — подсвеченная строка.
func (m model) usersBlock(w int) []string {
	st, f := m.st, m.user
	out := make([]string, usersRows)
	if len(f.accounts) == 0 {
		out[0] = " " + st.Dim.Render(trunc("no users yet: fill in the steps above", w-2))
		return out
	}
	first := max(0, min(f.row-usersRows+1, len(f.accounts)-usersRows))
	for r := range usersRows {
		i := first + r
		if i >= len(f.accounts) {
			break
		}
		role := "user"
		if f.accounts[i].admin {
			role = "admin"
		}
		name := pad(trunc(f.accounts[i].name, 16), 17) + pad(role, 5)
		var l string
		if m.inside && f.inList && f.row == i {
			hl := st.Highlight(theme.Active)
			l = st.Cursor.Render(theme.GlyphCursor) + hl.Render(" ") + st.GlyphOn(theme.Active) + hl.Render(" "+name+" ")
			if f.ask {
				l += " " + st.Chip(theme.Alert, "delete?")
			}
		} else {
			l = "  " + st.Glyph(theme.Active) + " " + st.Row.Render(name)
		}
		out[r] = l
	}
	return out
}

// strengthState — сложность пароля состоянием: пароля нет — серый,
// больше половины дисков зелёные — зелёный, иначе — красный.
func (m model) strengthState() (theme.State, string) {
	pass := m.user.text[fieldPass]
	if len(pass) == 0 {
		return theme.Inactive, "no password"
	}
	g := dialsGreen(strengthBits(pass, m.user.name()))
	if g*2 > len(strengthSteps) {
		return theme.Active, strengthWords[g]
	}
	return theme.Seen, strengthWords[g]
}

// lockLabel — подпись под замком в ячейке шириной w: глиф и сложность
// словом, по центру.
func (m model) lockLabel(w int) string {
	s, word := m.strengthState()
	return lipgloss.PlaceHorizontal(w, lipgloss.Center, m.st.Glyph(s)+" "+m.st.Row.Render(word))
}

// stepOK — шаг заполнен правильно.
func (f *userForm) stepOK(i userField) bool { return f.checkStep(i) == "" }

// stepColor — цвет имени шага i в цепочке (как шаги в powermenu).
func (m model) stepColor(i userField) color.Color {
	st, f := m.st, m.user
	switch {
	case f.err != "" && f.errAt == i:
		return st.Color(theme.Error)
	case i == f.sel && m.inside && !f.inList:
		return st.SlowBlink(m.now, st.Progress) // идёт ввод
	case i == f.sel && !f.inList:
		return st.Gray[3]
	case f.stepOK(i):
		return st.Shade(st.Active) // пройден
	case i < f.sel:
		return st.Color(theme.Paused) // пропустили
	}
	return st.Gray[2]
}

// linkColor — цвет линии к шагу i: от текущего шага — мигает оранжевым,
// к пройденному — тёмно-зелёная, иначе — серая.
func (m model) linkColor(i userField) color.Color {
	st, f := m.st, m.user
	switch {
	case i-1 == f.sel && m.inside && !f.inList:
		return st.SlowBlink(m.now, st.Progress)
	case f.stepOK(i-1) && i-1 != f.sel:
		return st.Shade(st.Active)
	}
	return st.Gray[0]
}

// stepsLine — цепочка шагов: name ──▶ password ──▶ repeat.
func (m model) stepsLine() string {
	var b strings.Builder
	for i := range nUserFields {
		if i > 0 {
			b.WriteString(m.arrowLink(m.linkColor(i)))
		}
		b.WriteString(lipgloss.NewStyle().Foreground(m.stepColor(i)).Render(userLabels[i]))
	}
	return b.String()
}

// fieldBox — поле текущего шага в рамке шириной w (три строки), справа —
// ячейка Caps Lock. Как поле пароля в neugier-guard.
func (m model) fieldBox(w int) []string {
	st, f := m.st, m.user
	line := lipgloss.NewStyle().Foreground(st.Line)
	capsText, capsStyle := theme.GlyphInactive+" caps", st.Dim
	if f.caps {
		capsText, capsStyle = theme.GlyphCheck+" CAPS", lipgloss.NewStyle().Foreground(st.Color(theme.Paused))
	}
	cell := len([]rune(capsText)) + 2
	in := max(w-2-cell-1, 12) // нутро поля

	label := st.Header
	if m.inside {
		label = st.Selected
	}
	text := f.text[f.sel]
	shown := string(text)
	if f.sel != fieldName {
		shown = strings.Repeat(theme.GlyphSecret, len(text))
	}
	room := in - 2 - 10 - 1 // пробел, подпись, место ввода
	if r := []rune(shown); len(r) > room {
		shown = "…" + string(r[len(r)-room+1:]) // длинное — видно конец, где печатают
	}
	body := " " + label.Render(pad(userLabels[f.sel], 10)) + st.Selected.Render(shown)
	if m.inside {
		body += lipgloss.NewStyle().Foreground(st.Blink(m.now, f.picked)).Render(theme.GlyphCaret)
	}
	return []string{
		" " + line.Render("┌"+strings.Repeat("─", in)+"┬"+strings.Repeat("─", cell)+"┐"),
		" " + line.Render("│") + pad(body, in) + line.Render("│") + " " + capsStyle.Render(capsText) + " " + line.Render("│"),
		" " + line.Render("└"+strings.Repeat("─", in)+"┴"+strings.Repeat("─", cell)+"┘"),
	}
}

// userNote — строка под полем шириной w: подсказка шага; у пароля — совет
// (сложность словом — под замком), а без картинки замка (glyphs) —
// сложность, диски знаками и совет; у повтора, когда он совпал, — «match».
func (m model) userNote(w int, glyphs bool) string {
	st, f := m.st, m.user
	switch {
	case f.sel == fieldPass && len(f.text[fieldPass]) > 0:
		pass := f.text[fieldPass]
		green := dialsGreen(strengthBits(pass, f.name()))
		if !glyphs { // сложность словом — под замком; здесь — только совет
			if a := strengthAdvice(pass, green); a != "" {
				return st.Dim.Render(trunc("stronger: "+a, w))
			}
			return ""
		}
		s := st.Header.Render("strength  ")
		if glyphs {
			for i, c := range m.dialColors() {
				g := theme.GlyphActive
				if i >= green {
					g = theme.Glyph(theme.Seen)
				}
				s += lipgloss.NewStyle().Foreground(c).Render(g) + " "
			}
			s += " "
		}
		s += st.Row.Render(strengthWords[green])
		if a := strengthAdvice(pass, green); a != "" {
			s += st.Dim.Render(" · " + a)
		}
		return s
	case f.sel == fieldRepeat && f.matches():
		return st.Glyph(theme.Active) + " " + st.Row.Render("passwords match")
	case f.sel == fieldPass:
		return st.Dim.Render(trunc("longer and mixed is stronger", w))
	}
	return st.Dim.Render(trunc(userNotes[f.sel], w))
}

// userHints — подсказки клавиш в форме user.
func (m model) userHints() []theme.KeyHint {
	f := m.user
	switch {
	case f.inList && f.ask:
		return []theme.KeyHint{{Key: "enter", Do: "delete"}, {Key: "esc", Do: "cancel"}}
	case f.inList:
		return []theme.KeyHint{{Key: "↑↓", Do: "move"}, {Key: "f", Do: "admin/user"}, {Key: "x", Do: "delete"},
			{Key: "tab", Do: "form"}, {Key: "esc", Do: "back"}}
	}
	do := "next"
	if f.sel == nUserFields-1 {
		do = "add user"
	}
	h := []theme.KeyHint{{Key: "enter", Do: do}, {Key: "esc", Do: "back"}}
	if len(f.accounts) > 0 {
		h = append(h, theme.KeyHint{Key: "tab", Do: "users"})
	}
	return h
}
