package main

import (
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"magicos/internal/theme"
)

// Шифрование в шаге layout — строки под размерами:
//
//	 ● encryption  on   luks
//	     ● passphrase  ••••••••   from pzgr
//	     ● repeat      ••••••••   match
//
// Поля пароля — вложенные строки, чуть правее.
//   - На строке encryption Enter — включить и выключить. Выключить —
//     значит забыть введённый пароль.
//   - На строке пароля или повтора Enter — печатать (буквы — в поле, а не
//     команды), Enter — к повтору и готово, Esc — перестать печатать.
//   - F там же — список пользователей (пункт user) вместо полей: Enter —
//     пароль выбранного пользователя переписывается в оба поля.
//   - Пункт disk настроен, только когда пароль введён и повтор совпал.
//
// Пароль живёт только в памяти и затирается при выходе. Шифрует диск
// установка (этап 9) готовой библиотекой, не аргументами команд.

// Строки шифрования — после строк размеров.
const (
	rowCrypt  = rowFS + 1 + iota // включено ли
	rowPass                      // пароль
	rowRepeat                    // повтор
)

// cryptMenuRows — сколько пользователей видно в списке сразу.
const cryptMenuRows = 3

// nRows — строк в шаге layout: размеры, шифрование и, если оно включено,
// поля пароля.
func (f *layoutForm) nRows() int {
	if f.crypt {
		return rowRepeat + 1
	}
	return rowCrypt + 1
}

// passMatch — пароль введён и повтор совпал.
func (f *layoutForm) passMatch() bool {
	return len(f.pass[0]) > 0 && slices.Equal(f.pass[0], f.pass[1])
}

// cryptOK — шифрование выключено или пароль готов.
func (f *layoutForm) cryptOK() bool { return !f.crypt || f.passMatch() }

// wipePass затирает пароль в памяти.
func (f *layoutForm) wipePass() {
	for i := range f.pass {
		clear(f.pass[i])
		f.pass[i] = nil
	}
	f.from = ""
}

// cryptKey — клавиша на строках шифрования (вне поля ввода).
func (m model) cryptKey(k string) (tea.Model, tea.Cmd) {
	f := &m.layout
	accs := m.user.accounts
	if f.menu {
		switch k {
		case "up", "k":
			f.menuRow = max(f.menuRow-1, 0)
			return m, nil
		case "down", "j":
			f.menuRow = min(f.menuRow+1, len(accs)-1)
			return m, nil
		case "enter":
			a := accs[f.menuRow]
			f.wipePass()
			f.pass[0], f.pass[1] = slices.Clone(a.pass), slices.Clone(a.pass)
			f.from = a.name
		}
		f.menu = false // Enter, Esc и остальное — закрыть список
		m.syncDisk()
		return m, nil
	}
	switch {
	case f.row == rowCrypt && k == "enter" && f.bootless && !f.crypt:
		// /boot внутри /: GRUB не откроет зашифрованный /.
		f.msg = "msdos table has one free slot: no room for /boot to encrypt"
	case f.row == rowCrypt && k == "enter":
		f.crypt = !f.crypt
		if !f.crypt {
			f.wipePass()
		}
	case (f.row == rowPass || f.row == rowRepeat) && k == "enter":
		f.typing, f.picked = true, time.Now()
	case (f.row == rowPass || f.row == rowRepeat) && k == "f":
		if len(accs) == 0 {
			f.msg = "no users yet: add one in user"
			break
		}
		f.menu, f.menuRow = true, 0
	}
	m.syncDisk()
	return m, nil
}

// cryptType — клавиша, пока печатается пароль.
func (m model) cryptType(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	f := &m.layout
	i := f.row - rowPass
	switch theme.Key(msg) {
	case "esc":
		f.typing = false
	case "enter":
		if f.row == rowPass {
			f.row, f.picked = rowRepeat, time.Now() // к повтору
		} else {
			f.typing = false
		}
	default:
		if t, ok := theme.EditText(msg, f.pass[i], 256); ok {
			f.pass[i], f.from = t, ""
		}
	}
	m.syncDisk()
	return m, nil
}

// --- Вид. ---

// cryptLines — строки шифрования шириной w (или список пользователей).
func (m model) cryptLines(w int) []string {
	st, f := m.st, &m.layout
	s, gc, val, note := theme.Inactive, st.Color(theme.Inactive), "off", ""
	if f.crypt {
		s, gc, val, note = theme.Active, st.Active, "on", "luks"
	}
	if f.menu {
		note = "copy password from"
	}
	out := []string{m.layoutRow(f.row == rowCrypt && !f.menu, 0, s, gc, pad("encryption", 12)+pad(val, 6), note, st.Dim, "", w)}
	if f.menu {
		accs := m.user.accounts
		top := min(max(f.menuRow-cryptMenuRows+1, 0), max(len(accs)-cryptMenuRows, 0))
		for i := top; i < min(top+cryptMenuRows, len(accs)); i++ {
			note := ""
			if accs[i].admin {
				note = "admin"
			}
			out = append(out, m.layoutRow(i == f.menuRow, 4, theme.Inactive, st.Gray[2], pad(accs[i].name, 18), note, st.Dim, "", w))
		}
		return out
	}
	if !f.crypt {
		return out
	}
	for i, label := range []string{"passphrase", "repeat"} {
		row := rowPass + i
		text := f.pass[i]
		shown := strings.Repeat(theme.GlyphSecret, min(len(text), 16))
		if row == f.row && f.typing && m.inside {
			shown += lipgloss.NewStyle().Foreground(st.Blink(m.now, f.picked)).Background(st.Tint[theme.Inactive]).Render(theme.GlyphCaret)
		}
		s, gc, note, ns := theme.Inactive, st.Color(theme.Inactive), "", st.Dim
		switch {
		case i == 0 && f.from != "":
			s, gc, note = theme.Active, st.Active, "from "+f.from
		case i == 0 && len(text) > 0:
			s, gc = theme.Active, st.Active
			note = strengthWords[dialsGreen(strengthBits(text, ""))]
		case i == 1 && f.passMatch():
			s, gc, note = theme.Active, st.Active, "match"
		case i == 1 && len(text) > 0 && !(row == f.row && f.typing):
			s, gc, note, ns = theme.Error, st.Color(theme.Error), "no match", st.Error
		}
		out = append(out, m.layoutRow(row == f.row, 4, s, gc, pad(label, 12)+pad(shown, 17), note, ns, "", w))
	}
	return out
}

// cryptHints — подсказки клавиш на строках шифрования.
func (m model) cryptHints() []theme.KeyHint {
	f := &m.layout
	switch {
	case f.menu:
		return []theme.KeyHint{{Key: "↑↓", Do: "move"}, {Key: "enter", Do: "copy password"}, {Key: "esc", Do: "cancel"}}
	case f.typing && f.row == rowPass:
		return []theme.KeyHint{{Key: "enter", Do: "repeat"}, {Key: "esc", Do: "stop typing"}}
	case f.typing:
		return []theme.KeyHint{{Key: "enter", Do: "done"}, {Key: "esc", Do: "stop typing"}}
	case f.row == rowCrypt:
		return []theme.KeyHint{{Key: "↑↓", Do: "move"}, {Key: "enter", Do: "on/off"}, {Key: "← esc", Do: "space"}}
	}
	return []theme.KeyHint{{Key: "↑↓", Do: "move"}, {Key: "enter", Do: "type"}, {Key: "f", Do: "from user"}, {Key: "← esc", Do: "space"}}
}
