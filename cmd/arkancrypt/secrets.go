package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"magicos/internal/theme"
)

// Поля паролей в меню настроек, экран ключа восстановления, бэкап (B) и
// восстановление (R) в окне.
//
// Формы — под строками настроек: смена пароля — current, new, repeat;
// добавить и удалить ключ — password (он подтверждает). ↑/↓ или Tab — поле,
// Enter — следующее поле или сделать, Esc — отменить. Делает cryptsetup в
// фоне, под замком «updating» (keys.go).
//
// Новый ключ восстановления показывается один раз — на весь экран
// (в строчном окне — alt-screen: в прокрутку терминала он не попадает).
// Enter — записал, экран закрывается, ключ затирается в памяти.

const (
	formNone = iota
	formPass
	formAddKey
	formDelKey
	formDelete // удалить архив (delete.go)
)

type (
	// keyMsg — чем кончилась смена пароля или ключа.
	keyMsg struct {
		form int
		key  []byte // новый ключ восстановления
		err  error
	}
	backupMsg struct {
		path string
		err  error
	}
	restoreMsg struct{ err error }
)

// slotCount — сколько слотов ключей занято; -1 — не узнать.
func slotCount(p paths) int {
	s, err := keySlots(p.Archive())
	if err != nil {
		return -1
	}
	return len(s)
}

// formFields — подписи полей формы f.
func formFields(f int) []string {
	if f == formPass {
		return []string{"current", "new", "repeat"}
	}
	return []string{"password"}
}

// formField — поле i формы: current — old, new — pass, repeat — repeat.
func (m *model) formField(i int) *secretField {
	switch i {
	case 1:
		return &m.pass
	case 2:
		return &m.repeat
	}
	return &m.old
}

func (m model) openForm(f int) (tea.Model, tea.Cmd) {
	m.dropForm()
	m.form, m.field, m.picked = f, 0, time.Now()
	return m, tea.Batch(m.tick(), func() tea.Msg { return layoutMsg(swayLayout()) })
}

// dropForm убирает форму и затирает её поля.
func (m *model) dropForm() {
	m.form, m.field = formNone, 0
	m.old.wipe()
	m.pass.wipe()
	m.repeat.wipe()
}

func (m model) formKey(msg tea.KeyPressMsg, k string) (tea.Model, tea.Cmd) {
	n := len(formFields(m.form))
	pick := func(i int) {
		if i != m.field {
			m.field, m.picked = i, time.Now()
		}
	}
	switch k {
	case "esc", "ctrl+c":
		m.dropForm()
		return m, nil
	case "up", "shift+tab":
		pick(max(m.field-1, 0))
		return m, nil
	case "down", "tab":
		pick(min(m.field+1, n-1))
		return m, nil
	case "enter":
		if len(m.formField(m.field).text) == 0 {
			return m, nil
		}
		if m.field < n-1 {
			pick(m.field + 1)
			return m, nil
		}
		if m.form == formDelete && deleteLeft(m.delAt, time.Now()) > 0 {
			return m, nil // отсчёт ещё идёт: Enter ничего не делает
		}
		if m.form == formPass && !equalRunes(m.pass.text, m.repeat.text) {
			m.statusS, m.status = theme.Error, "passwords differ"
			m.repeat.wipe()
			return m, nil
		}
		return m.runForm()
	}
	f := m.formField(m.field)
	if text, ok := theme.EditText(msg, f.text, PassLimit); ok {
		f.text = text
		if m.statusS == theme.Error {
			m.status = ""
		}
	}
	return m, nil
}

// runForm — сделать то, о чём форма, в фоне.
func (m model) runForm() (tea.Model, tea.Cmd) {
	if m.form == formDelete {
		return m.startDelete()
	}
	form, archive, p := m.form, m.p.Archive(), m.p
	old, pass := m.old.bytes(), []byte(nil)
	if form == formPass {
		pass = m.pass.bytes()
	}
	m.dropForm()
	m.status, m.working = "", "updating"
	run := func() tea.Msg {
		defer clear(old)
		defer clear(pass)
		lock, err := lockState(p, "updating")
		if err != nil {
			return keyMsg{form: form, err: err}
		}
		defer lock.Close()
		msg := keyMsg{form: form}
		switch form {
		case formPass:
			msg.err = changePass(archive, old, pass)
		case formAddKey:
			msg.key, msg.err = addRecoveryKey(archive, old)
		case formDelKey:
			msg.err = removeRecoveryKey(archive, old)
		}
		return msg
	}
	return m, tea.Batch(run, m.tick())
}

// secretsUpdate — сообщения форм, бэкапа и восстановления; ok — сообщение
// было из них.
func (m model) secretsUpdate(msg tea.Msg) (tea.Model, tea.Cmd, bool) {
	switch msg := msg.(type) {
	case keyMsg:
		m.working = ""
		m.slots = slotCount(m.p)
		if msg.err != nil {
			m.statusS, m.status = theme.Error, explain(msg.err)
			return m, m.refresh(), true
		}
		m.statusS = theme.Inactive
		switch msg.form {
		case formPass:
			m.status = "password changed · old backups open with the old one"
		case formAddKey:
			m.shownKey, m.status = msg.key, "recovery key added"
		case formDelKey:
			m.status = "recovery key removed · old backups still open with it"
		}
		return m, m.refresh(), true
	case deletedMsg:
		m.working = ""
		m.slots = slotCount(m.p)
		switch {
		case len(msg.holders) > 0:
			m.snap.holders = msg.holders
			m.statusS, m.status = theme.Busy, "files in use · not deleted"
		case msg.err != nil:
			m.statusS, m.status = theme.Error, explain(msg.err)
		default:
			m.settings, m.snap.holders = false, nil
			m.statusS, m.status = theme.Inactive, "archive deleted · backups stay"
		}
		return m, m.refresh(), true
	case backupMsg:
		m.working = ""
		m.statusS, m.status = theme.Inactive, "backup · "+tilde(m.p, msg.path)
		if msg.err != nil {
			m.statusS, m.status = theme.Error, explain(msg.err)
		}
		return m, m.refresh(), true
	case restoreMsg:
		m.working = ""
		m.statusS, m.status = theme.Inactive, "restored"
		if msg.err != nil {
			m.statusS, m.status = theme.Error, explain(msg.err)
		}
		return m, m.refresh(), true
	}
	return m, nil, false
}

// hideKey — ключ записан: экран закрыть, ключ затереть.
func (m *model) hideKey() {
	clear(m.shownKey)
	m.shownKey = nil
}

// formLines — поля формы шириной w (раскладка — keysLine).
func (m model) formLines(st theme.Styles, w int) []string {
	if m.form == formNone {
		return nil
	}
	var out []string
	for i, label := range formFields(m.form) {
		out = append(out, m.secretLine(st, label, *m.formField(i), i == m.field, w))
	}
	return out
}

func (m model) formHints() []theme.KeyHint {
	h := func(k, d string) theme.KeyHint { return theme.KeyHint{Key: k, Do: d} }
	last := m.field == len(formFields(m.form))-1
	do := "next"
	if last {
		do = map[int]string{formPass: "change", formAddKey: "add key", formDelKey: "remove key", formDelete: "delete"}[m.form]
		if m.form == formDelete && deleteLeft(m.delAt, m.now) > 0 {
			do = "wait"
		}
	}
	hs := []theme.KeyHint{h("enter", do)}
	if m.form == formPass {
		hs = append(hs, h("↑↓", "field"))
	}
	return append(hs, h("esc", "cancel"))
}

// keyRows — экран нового ключа восстановления.
func (m model) keyRows(st theme.Styles) []string {
	return []string{
		"  " + st.Header.Render("recovery key"),
		"",
		"    " + fg(st.Gray[3], string(m.shownKey)),
		"",
		"  " + fg(st.Color(theme.Paused), theme.GlyphCheck+" write it down · it is shown once"),
		"  " + st.Dim.Render("it opens the archive like a password"),
		"  " + st.Dim.Render("letters or dashes may be typed any way"),
	}
}

// canBackup — бэкап (B): архив есть и полностью закрыт.
func (m model) canBackup() bool {
	sn := m.snap
	return m.loaded && sn.err == nil && sn.exists && sn.s.Stage == stClosed && sn.doing == ""
}

// canRestore — восстановление (R): архива нет.
func (m model) canRestore() bool {
	sn := m.snap
	return m.loaded && sn.err == nil && !sn.exists && sn.s.Stage == stClosed && sn.doing == ""
}

func (m model) startBackup() (tea.Model, tea.Cmd) {
	m.status, m.working = "", "backing up"
	u, p := m.u, m.p
	run := func() tea.Msg {
		lock, err := lockState(p, "backing up")
		if err != nil {
			return backupMsg{err: err}
		}
		defer lock.Close()
		s, err := u.find(p.Archive())
		if err != nil {
			return backupMsg{err: err}
		}
		if s.Stage != stClosed {
			return backupMsg{err: errBackupOpen}
		}
		path, err := makeBackup(p, time.Now())
		return backupMsg{path: path, err: err}
	}
	return m, tea.Batch(run, m.tick())
}

// openRestore — R: список бэкапов из домашней папки.
func (m model) openRestore() (tea.Model, tea.Cmd) {
	m.backups, m.pick = listBackups(m.p), 0
	if len(m.backups) == 0 {
		m.statusS, m.status = theme.Error, errNoBackups.Error()
		return m, nil
	}
	m.choosing, m.status = true, ""
	return m, nil
}

func (m model) chooseKey(k string) (tea.Model, tea.Cmd) {
	switch k {
	case "esc", "backspace", "q":
		m.choosing = false
	case "ctrl+c":
		return m.exit()
	case "h":
		m.help = true
	case "up", "k":
		m.pick = max(m.pick-1, 0)
	case "down", "j":
		m.pick = min(m.pick+1, len(m.backups)-1)
	case "enter", "f":
		file := m.backups[m.pick]
		m.choosing, m.status, m.working = false, "", "restoring"
		u, p := m.u, m.p
		run := func() tea.Msg {
			lock, err := lockState(p, "restoring")
			if err != nil {
				return restoreMsg{err}
			}
			defer lock.Close()
			s, err := u.find(p.Archive())
			if err != nil {
				return restoreMsg{err}
			}
			if s.Stage != stClosed {
				return restoreMsg{errBackupOpen}
			}
			return restoreMsg{restoreBackup(p, file)}
		}
		return m, tea.Batch(run, m.tick())
	}
	return m, nil
}

// restoreRows — список бэкапов: новые сверху, у каждого — размер. Не
// влезают — окно n строк вокруг выбранного.
func (m model) restoreRows(st theme.Styles, n int) []string {
	out := []string{"  " + st.Header.Render("restore from ~"), ""}
	n = max(n-len(out), 1)
	first := min(max(m.pick-n/2, 0), max(len(m.backups)-n, 0))
	for i := first; i < len(m.backups) && i < first+n; i++ {
		f := m.backups[i]
		size := ""
		if fi, err := os.Stat(f); err == nil {
			size = strings.TrimSpace(humanSize(uint64(fi.Size())))
		}
		cur, name := "  ", st.Row
		if i == m.pick {
			cur, name = fg(st.Gray[3], theme.GlyphCursor)+" ", st.Selected
		}
		out = append(out, cur+name.Render(filepath.Base(f))+st.Dim.Render(fmt.Sprintf("  %s", size)))
	}
	return out
}

func (m model) chooseHints() []theme.KeyHint {
	return []theme.KeyHint{{Key: "↑↓", Do: "select"}, {Key: "enter", Do: "restore"}, {Key: "esc", Do: "cancel"}}
}
