package main

import (
	"fmt"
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
//   - recovery key: одно состояние (без фона), а не выключатель: «○ none» —
//     ключа нет, Enter добавляет (пароль, потом экран с ключом); «● added»
//     — есть, X ставит «remove?» и поле пароля, Enter с паролем
//     удаляет. Ключей несколько (добавляли через cryptsetup) — «● 2 keys», и
//     удаляются все: какой из них наш, по заголовку не видно;
//   - delete archive: X ставит «delete?» с отсчётом и поле пароля, Enter —
//     только после отсчёта (delete.go).
//
// ↑/↓ — строка, S или Esc — закрыть меню. Служба watch подхватывает новое
// значение сама.

const (
	setIdleOn = iota
	setIdleTime
	setPassword
	setRecovery
	setDelete
	nSettings
)

var settingNames = [nSettings]string{"idle close", "idle time", "password", "recovery key", "delete archive"}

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

const errZeroIdle = plain("can't be zero")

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
// никому не виден, и менять в нём нечего. Файл архива удалили — тоже нечего.
func (m model) canSettings() bool {
	s := m.snap.s
	return m.loaded && s.Stage == stMounted && !s.Other && !s.Gone
}

func (m model) openSettings() (tea.Model, tea.Cmd) {
	m.settings, m.setSel, m.conf, m.status = true, 0, loadConf(m.p), ""
	m.slots = 0 // узнает cryptsetup, в фоне
	return m, m.countSlots()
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
		m.toggleHelp(msg)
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
		case setPassword:
			return m.openForm(formPass)
		case setRecovery:
			if m.slots == 1 {
				return m.openForm(formAddKey)
			}
		}
	case "x":
		m.status = ""
		if m.setSel == setRecovery && m.slots > 1 {
			return m.openForm(formDelKey)
		}
		if m.setSel == setDelete {
			return m.openDelete()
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
			m.fail(errZeroIdle)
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
		m.fail(err)
		return m, nil
	}
	m.conf, m.status = c, ""
	return m, nil
}

// settingsRows — строки меню настроек шириной w (без рамки).
func (m model) settingsRows(st theme.Styles, w int) []string {
	var rows []string
	for i := range nSettings {
		rows = append(rows, m.settingRow(st, i, w))
		if i == setIdleTime { // автозакрытие — отдельно от пароля и ключа
			rows = append(rows, sepLine(st, w))
		}
	}
	return rows // под строками — поля паролей (formLines), если открыты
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
			word := "checking"
			if m.slots < 0 {
				word = "unknown"
			}
			row += bg.Render(" ") + bg.Foreground(st.Gray[1]).Render(word)
		case m.slots > 1: // состояние — цветом и глифом, без фона
			word := "added"
			if m.slots > 2 { // ключи добавляли и мимо arkancrypt: какой из них его, не видно
				word = fmt.Sprintf("%d keys", m.slots-1)
			}
			row += bg.Render(" ") + bg.Foreground(st.Color(theme.Active)).Render(theme.GlyphActive+" "+word)
		default:
			row += bg.Render(" ") + bg.Foreground(st.Gray[2]).Render(theme.GlyphInactive+" none")
		}
		switch m.form {
		case formAddKey:
			row += bg.Render("  ") + st.Chip(theme.Progress, "add key?")
		case formDelKey:
			row += bg.Render("  ") + st.Chip(theme.Alert, "remove?")
		}
	case setDelete:
		if m.form == formDelete {
			q := "delete?"
			if n := deleteLeft(m.delAt, m.now); n > 0 {
				q = fmt.Sprintf("delete? %ds", n)
			}
			row += bg.Render(" ") + st.Chip(theme.Alert, q)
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
	case setDelete:
		hs = append(hs, h("x", "delete"))
	}
	return append(hs, h("s", "done"))
}
