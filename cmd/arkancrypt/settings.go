package main

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"magicos/internal/theme"
)

// Настройки (S) — как в intrusive, только на открытом архиве. Строки:
//
//   - idle close: off/on, Enter (или F) переключает и сразу сохраняет;
//   - idle time: часы и минуты простоя. Enter (или F) — править в строке:
//     ←/→ — ячейка, ↑/↓ — значение по кругу, цифры — как на табло в clock
//     (первая встаёт в правый разряд, следующая сдвигает её влево; больше
//     предела — предел). Enter или F — сохранить, Esc — отменить;
//   - password: Enter — поля current, new, repeat (secrets.go);
//   - recovery key: off/on — есть ли ключ. Нет — Enter добавляет (пароль,
//     потом экран с ключом); есть — X ставит «remove key?» и поле пароля,
//     Enter с паролем удаляет.
//
// ↑/↓ — строка, S или Esc — закрыть меню. Служба watch подхватывает новое
// значение сама.

const (
	setIdleOn = iota
	setIdleTime
	setPassword
	setRecovery
	nSettings
)

var settingNames = [nSettings]string{"idle close", "idle time", "password", "recovery key"}

const settingLabelW = 14

// idleCell — ячейка времени простоя: часы или минуты.
type idleCell struct {
	max  int
	post string
	name string
}

var idleCells = [2]idleCell{
	{23, "h", "hours idle before the archive closes"},
	{59, "m", "minutes idle before the archive closes"},
}

var errZeroIdle = errors.New("can't be zero")

// idleField — правка времени простоя в строке.
type idleField struct {
	v      [2]int // часы, минуты
	cell   int
	typed  bool
	picked time.Time // когда выбрали ячейку: она коротко гаснет (theme.Blink)
}

func newIdleField(min int) *idleField {
	return &idleField{v: [2]int{min / 60, min % 60}, picked: time.Now()}
}

func (f *idleField) move(d int) {
	c := min(max(f.cell+d, 0), len(f.v)-1)
	if c != f.cell {
		f.picked = time.Now()
	}
	f.cell, f.typed = c, false
}

func (f *idleField) step(d int) {
	f.typed = false
	n := idleCells[f.cell].max + 1
	f.v[f.cell] = ((f.v[f.cell]+d)%n + n) % n
}

func (f *idleField) digit(d int) {
	v := d
	if f.typed {
		v = (f.v[f.cell]*10 + d) % 100
	}
	f.v[f.cell] = min(v, idleCells[f.cell].max)
	f.typed = true
}

func (f *idleField) minutes() int { return f.v[0]*60 + f.v[1] }

// canSettings — настройки доступны только на открытом архиве: закрытым он
// никому не виден, и менять в нём нечего.
func (m model) canSettings() bool {
	return m.loaded && m.snap.s.Stage == stMounted && !m.snap.s.Other
}

func (m model) openSettings() (tea.Model, tea.Cmd) {
	m.settings, m.setSel, m.conf, m.status = true, 0, loadConf(m.p), ""
	m.slots = slotCount(m.p)
	return m, nil
}

func (m model) settingsKey(msg tea.KeyPressMsg, k string) (tea.Model, tea.Cmd) {
	if m.edit != nil {
		return m.editKey(k)
	}
	if m.form != formNone {
		return m.formKey(msg, k)
	}
	switch k {
	case "s", "esc", "backspace", "q":
		m.settings = false
		return m, nil
	case "ctrl+c":
		return m.exit()
	case "h":
		m.help = true
	case "up", "k":
		m.setSel = max(m.setSel-1, 0)
	case "down", "j":
		m.setSel = min(m.setSel+1, nSettings-1)
	case "enter", "f":
		m.status = ""
		switch m.setSel {
		case setIdleOn:
			c := m.conf
			c.IdleOff = !c.IdleOff
			return m.saveSettings(c)
		case setIdleTime:
			m.edit = newIdleField(m.conf.idleMinutes())
			return m, m.tick()
		case setPassword:
			return m.openForm(formPass)
		case setRecovery:
			if m.slots == 1 {
				return m.openForm(formAddKey)
			}
		}
	case "x":
		if m.setSel == setRecovery && m.slots > 1 {
			m.status = ""
			return m.openForm(formDelKey)
		}
	}
	return m, nil
}

// editKey — клавиши, пока правится время простоя.
func (m model) editKey(k string) (tea.Model, tea.Cmd) {
	f := m.edit
	switch k {
	case "esc", "backspace", "q":
		m.edit = nil
		m.status = ""
	case "ctrl+c":
		return m.exit()
	case "left":
		f.move(-1)
	case "right":
		f.move(+1)
	case "up", "k":
		f.step(+1)
	case "down", "j":
		f.step(-1)
	case "enter", "f":
		if f.minutes() == 0 {
			m.statusS, m.status = theme.Error, errZeroIdle.Error()
			return m, nil
		}
		c := m.conf
		c.IdleMin = f.minutes()
		m.edit = nil
		return m.saveSettings(c)
	default:
		if len(k) == 1 && k[0] >= '0' && k[0] <= '9' {
			f.digit(int(k[0] - '0'))
		}
	}
	return m, nil
}

func (m model) saveSettings(c conf) (tea.Model, tea.Cmd) {
	if err := saveConf(m.p, c); err != nil {
		m.statusS, m.status = theme.Error, firstLine(err.Error())
		return m, nil
	}
	m.conf, m.status = c, ""
	return m, nil
}

// settingsRows — строки меню настроек шириной w (без рамки).
func (m model) settingsRows(st theme.Styles, w int) []string {
	var rows []string
	if m.form == formNone {
		rows = []string{"  " + st.Header.Render("settings"), ""}
	}
	for i := range nSettings {
		rows = append(rows, m.settingRow(st, i, w))
	}
	if m.form != formNone {
		return rows // под строками — поля паролей (formLines)
	}
	notes := []string{"no input this long — archive closes", "files in use — it waits for them"}
	switch m.setSel {
	case setPassword:
		notes = []string{"data stays as it is · only the password changes", "old backups open with the old password"}
	case setRecovery:
		notes = []string{"opens the archive if the password is forgotten", "shown once · write it down"}
	}
	if m.edit != nil {
		notes = []string{idleCells[m.edit.cell].name}
	}
	rows = append(rows, "")
	for _, n := range notes {
		rows = append(rows, "  "+st.Dim.Render(n))
	}
	return rows
}

// settingRow — строка настройки, как в intrusive: под курсором — курсор ›
// и тусклая подложка во всю ширину.
func (m model) settingRow(st theme.Styles, i, w int) string {
	selected := i == m.setSel
	bg, cur, text := lipgloss.NewStyle(), " ", st.Header
	if selected {
		bg = bg.Background(st.Tint[theme.Inactive])
		cur, text = theme.GlyphCursor, st.Selected.Background(st.Tint[theme.Inactive])
	}
	row := bg.Foreground(st.Gray[3]).Render(cur+" ") + text.Render(fmt.Sprintf("%-*s", settingLabelW, settingNames[i]))
	switch i {
	case setIdleOn:
		on := m.conf.idleOn()
		row += st.Button(theme.Off, "off", !on) + bg.Render(" ") + st.Button(theme.Active, "on", on)
	case setIdleTime:
		val, dim := bg.Foreground(st.Gray[3]), bg.Foreground(st.Gray[1])
		mins := m.conf.idleMinutes()
		v, edit := [2]int{mins / 60, mins % 60}, -1
		if m.edit != nil {
			v, edit = m.edit.v, m.edit.cell
		}
		row += bg.Render(" ") // значения — под подписями кнопок «off on»
		for j, c := range idleCells {
			if j > 0 {
				row += dim.Render(" ")
			}
			n := val
			if j == edit {
				n = bg.Foreground(st.Blink(m.now, m.edit.picked))
			}
			row += n.Render(fmt.Sprintf("%02d", v[j])) + dim.Render(c.post)
		}
		row += bg.Foreground(st.Gray[0]).Render(" idle")
	case setPassword:
		row += bg.Render(" ") + bg.Foreground(st.Gray[2]).Render("••••••••")
		if m.form == formPass {
			row += bg.Render("  ") + st.Chip(theme.Progress, "change?")
		}
	case setRecovery:
		switch {
		case m.slots < 1:
			row += bg.Render(" ") + bg.Foreground(st.Gray[1]).Render("unknown")
		default:
			on := m.slots > 1
			row += st.Button(theme.Off, "off", !on) + bg.Render(" ") + st.Button(theme.Active, "on", on)
		}
		switch m.form {
		case formAddKey:
			row += bg.Render("  ") + st.Chip(theme.Progress, "add key?")
		case formDelKey:
			row += bg.Render("  ") + st.Chip(theme.Alert, "remove key?")
		}
	}
	return row + bg.Render(strings.Repeat(" ", max(w-lipgloss.Width(row), 0)))
}

func (m model) settingsHints() []theme.KeyHint {
	h := func(k, d string) theme.KeyHint { return theme.KeyHint{Key: k, Do: d} }
	if m.edit != nil {
		return []theme.KeyHint{h("←→", "field"), h("↑↓ 0-9", "value"), h("enter", "save"), h("esc", "cancel")}
	}
	if m.form != formNone {
		return m.formHints()
	}
	hs := []theme.KeyHint{h("↑↓", "select")}
	switch m.setSel {
	case setIdleOn:
		hs = append(hs, h("enter", "on/off"))
	case setIdleTime:
		hs = append(hs, h("enter", "edit"))
	case setPassword:
		hs = append(hs, h("enter", "change"))
	case setRecovery:
		if m.slots == 1 {
			hs = append(hs, h("enter", "add"))
		} else if m.slots > 1 {
			hs = append(hs, h("x", "remove"))
		}
	}
	return append(hs, h("s", "done"))
}

// fileExists — есть ли файл (отметки службы watch).
func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}
