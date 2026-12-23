package main

import (
	"context"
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
// Enter — записал, экран закрывается, ключ затирается в памяти. Архив
// закрылся или нажали тревожную кнопку — ключ с экрана убирается сразу.

const (
	formNone = iota
	formPass
	formAddKey
	formDelKey
	formDelete // удалить архив (delete.go)
)

// keyUnseen — ключ добавлен, но на экране его уже нет (или и не было).
const keyUnseen = "recovery key was not shown to the end · remove it, add a new one"

const errSmall = plain("make the window bigger first")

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

func (m model) countSlots() tea.Cmd {
	p := m.p
	return func() tea.Msg { return slotsMsg(slotCount(p)) }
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
	if f == formAddKey && !m.keyFits() {
		m.fail(errSmall) // ключ показывается один раз: он должен влезть целиком
		return m, nil
	}
	m.form, m.field, m.picked = f, 0, time.Now()
	cmd := m.watchLayout()
	return m, cmd
}

// dropForm убирает форму и затирает её поля.
func (m *model) dropForm() {
	m.form, m.field = formNone, 0
	m.old.wipe()
	m.pass.wipe()
	m.repeat.wipe()
}

func (m model) formKey(msg tea.KeyPressMsg, k string) (tea.Model, tea.Cmd) {
	last := len(formFields(m.form)) - 1
	next := func() {
		if m.form == formPass && m.field == 1 {
			m.warnWeak(m.pass)
		}
		m.pickField(min(m.field+1, last))
	}
	switch k {
	case "esc", "ctrl+c":
		m.dropForm()
		m.status = ""
	case "up", "shift+tab":
		m.pickField(max(m.field-1, 0))
	case "down", "tab":
		next()
	case "enter":
		switch {
		case len(m.formField(m.field).text) == 0:
		case m.field < last:
			next()
		case m.form == formDelete && deleteLeft(m.delAt, time.Now()) > 0:
			// отсчёт ещё идёт: Enter ничего не делает
		case m.form == formPass && (len(m.old.text) == 0 || len(m.pass.text) == 0):
			m.pickField(0) // дошли сюда стрелками, пропустив поле
			if len(m.old.text) > 0 {
				m.pickField(1)
			}
		case m.form == formPass && !equalRunes(m.pass.text, m.repeat.text):
			m.repeat.wipe()
			m.fail(errDiffer)
		default:
			return m.runForm()
		}
	default:
		m.typed(m.formField(m.field), msg)
	}
	return m, nil
}

// runForm — сделать то, о чём форма, в фоне.
func (m model) runForm() (tea.Model, tea.Cmd) {
	if m.form == formDelete {
		return m.startDelete()
	}
	form, p := m.form, m.p
	old, pass := m.old.bytes(), []byte(nil)
	if form == formPass {
		pass = m.pass.bytes()
	}
	m.dropForm()
	m.begin("updating")
	m.hush = false
	return m, m.jobs.do(func() tea.Msg {
		defer clear(old)
		defer clear(pass)
		msg := keyMsg{form: form}
		lock, err := lockWait(p, "updating", LockWait)
		if err != nil {
			msg.err = err
			return msg
		}
		defer lock.Close()
		switch form {
		case formPass:
			msg.err = changePass(p.Archive(), old, pass)
		case formAddKey:
			msg.key, msg.err = addRecoveryKey(p.Archive(), old)
		case formDelKey:
			msg.err = removeRecoveryKey(p.Archive(), old)
		}
		return msg
	})
}

// keyDone — пароль или ключ сменили (или нет).
func (m model) keyDone(msg keyMsg) (tea.Model, tea.Cmd) {
	cmd := tea.Batch(m.ended("updating"), m.countSlots())
	switch {
	case msg.err != nil:
		m.fail(msg.err)
	case msg.form == formPass:
		m.say(theme.Inactive, "password changed · old backups open with the old one")
	case msg.form == formDelKey:
		m.say(theme.Inactive, "recovery key removed · old backups still open with it")
	case m.hush || m.snap.s.Stage != stMounted: // тревога: на экране ему не место
		clear(msg.key)
		m.say(theme.Paused, keyUnseen)
	default:
		m.shownKey = msg.key
		m.say(theme.Inactive, "recovery key added")
	}
	m.hush = false
	return m.after(cmd)
}

// hideKey — ключ записан: экран закрыть, ключ затереть.
func (m *model) hideKey() {
	clear(m.shownKey)
	m.shownKey = nil
}

// concealKey — убрать ключ с экрана, не дожидаясь Enter.
func (m *model) concealKey() {
	if m.shownKey != nil {
		m.hideKey()
		m.say(theme.Paused, keyUnseen)
	}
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

// Экран ключа: в одну строку, а в узком окне — группами в несколько строк:
// обрезанный ключ хуже, чем никакого.
const (
	keyIndent = 4
	keyRowsN  = 7 // строк на экране ключа, когда он в одну строку
)

// keyWrap — строки ключа шириной не больше w; nil — не влезает и группа.
func keyWrap(key string, w int) []string {
	perRow := (w - keyIndent + 1) / (KeyGroup + 1)
	if perRow < 1 {
		return nil
	}
	groups := strings.Split(key, "-")
	var out []string
	for i := 0; i < len(groups); i += perRow {
		row := strings.Join(groups[i:min(i+perRow, len(groups))], "-")
		if i+perRow < len(groups) {
			row += "-"
		}
		out = append(out, row)
	}
	return out
}

// keyFits — новый ключ влезет на экран целиком.
func (m model) keyFits() bool {
	iw, ih := m.frameSize()
	if !m.window && m.height > 0 {
		ih = min(ih, m.height-2)
	}
	sample := strings.Repeat("0000-", KeyGroups-1) + "0000"
	rows := keyWrap(sample, iw-1)
	return rows != nil && len(rows)+1 <= ih
}

// keyRows — экран нового ключа восстановления, не больше n строк шириной w.
func (m model) keyRows(st theme.Styles, w, n int) []string {
	key := keyWrap(string(m.shownKey), w-1)
	if key == nil || len(key)+1 > n {
		return []string{"  " + fg(st.Color(theme.Paused), theme.GlyphCheck+" make the window bigger")}
	}
	out := []string{"  " + st.Header.Render("recovery key")}
	pad := len(key)+keyRowsN-1 <= n // есть место на пустые строки
	if pad {
		out = append(out, "")
	}
	for _, r := range key {
		out = append(out, strings.Repeat(" ", keyIndent)+fg(st.Gray[3], r))
	}
	if pad {
		out = append(out, "")
	}
	out = append(out, m.note(st, theme.Paused, "write it down · it is shown once", w)...)
	for _, l := range append(wrap("it opens the archive like a password", w-3), wrap("letters or dashes may be typed any way", w-3)...) {
		out = append(out, "  "+st.Dim.Render(l))
	}
	return out[:min(len(out), n)]
}

// canBackup — бэкап (B): архив есть, цел и полностью закрыт.
func (m model) canBackup() bool {
	sn := m.snap
	return m.loaded && sn.err == nil && sn.exists && sn.fault == "" && sn.s.Stage == stClosed && sn.doing == ""
}

// canRestore — восстановление (R): архива нет.
func (m model) canRestore() bool {
	sn := m.snap
	return m.loaded && sn.err == nil && !sn.exists && sn.s.Stage == stClosed && sn.doing == ""
}

func (m model) startBackup() (tea.Model, tea.Cmd) {
	u, p := m.u, m.p
	cmd := m.run("backing up", func(ctx context.Context) tea.Msg {
		path, err := backupNow(ctx, u, p)
		return backupMsg{path, err}
	})
	return m, cmd
}

// openRestore — R: список бэкапов из домашней папки.
func (m model) openRestore() (tea.Model, tea.Cmd) {
	m.backups, m.pick = listBackups(m.p), 0
	if len(m.backups) == 0 {
		m.fail(errNoBackups)
		return m, nil
	}
	m.choosing, m.status = true, ""
	return m, nil
}

func (m model) chooseKey(msg tea.KeyPressMsg, k string) (tea.Model, tea.Cmd) {
	switch k {
	case "esc", "backspace", "q":
		m.choosing = false
	case "ctrl+c":
		return m.exit()
	case "h":
		m.toggleHelp(msg)
	case "up", "k":
		m.pick = max(m.pick-1, 0)
	case "down", "j":
		m.pick = min(m.pick+1, len(m.backups)-1)
	case "enter", "f":
		file := m.backups[m.pick].Path
		m.choosing = false
		u, p := m.u, m.p
		cmd := m.run("restoring", func(ctx context.Context) tea.Msg { return restoreMsg{restoreNow(ctx, u, p, file)} })
		return m, cmd
	}
	return m, nil
}

// restoreRows — список бэкапов: новые сверху, у каждого — когда сделан (из
// имени файла: «arkancrypt-» и «.tar.zst» есть у всех) и размер. Не влезают —
// окно n строк вокруг выбранного.
func (m model) restoreRows(st theme.Styles, n int) []string {
	out := []string{"  " + st.Header.Render("restore from ~"), ""}
	n = max(n-len(out), 1)
	first := min(max(m.pick-n/2, 0), max(len(m.backups)-n, 0))
	short := func(b backup) string {
		before, after, _ := strings.Cut(BackupGlob, "*")
		return theme.Safe(strings.TrimSuffix(strings.TrimPrefix(filepath.Base(b.Path), before), after))
	}
	nameW := 0
	for _, b := range m.backups {
		nameW = max(nameW, width(short(b)))
	}
	for i := first; i < len(m.backups) && i < first+n; i++ {
		b := m.backups[i]
		cur, name := "  ", st.Row
		if i == m.pick {
			cur, name = fg(st.Gray[3], theme.GlyphCursor)+" ", st.Selected
		}
		out = append(out, cur+name.Render(pad(short(b), nameW))+st.Dim.Render("  "+humanSize(uint64(b.Size))))
	}
	return out
}

func (m model) chooseHints() []theme.KeyHint {
	return []theme.KeyHint{{Key: "↑↓", Do: "select"}, {Key: "enter", Do: "restore"}, {Key: "esc", Do: "cancel"}}
}
