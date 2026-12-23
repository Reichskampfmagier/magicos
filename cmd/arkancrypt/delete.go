package main

import (
	"os"
	"time"

	tea "charm.land/bubbletea/v2"
)

// Удаление архива — в настройках, строка delete archive. X ставит у строки
// «delete?» с отсчётом DeleteWait и поле пароля; Enter до конца отсчёта
// ничего не делает, после — с паролем удаляет. Esc снимает вопрос.
//
// Что делает (deleteArchive), под замком «deleting»:
//  1. пароль проверяет cryptsetup (ключ восстановления вместо пароля не
//     принимается, как и в других формах);
//  2. архив закрывается, как F (файлы заняты — ничего не удаляется);
//  3. cryptsetup erase затирает слоты ключей в заголовке: на SSD блоки
//     удалённого файла могут пережить удаление, но без слотов их не
//     открыть даже паролем;
//  4. файл архива удаляется, ссылка ~/Depot — тоже, если она наша. Archive.img
//     — ссылка (архив на другом диске) — удаляются и она, и сам файл.
//
// Бэкапы (~/arkancrypt-*.tar.zst) остаются: из них архив восстанавливается
// (R) — со старым паролем.

// DeleteWait — отсчёт перед тем, как Enter удалит архив.
const DeleteWait = 10 * time.Second

// deleteLeft — сколько целых секунд отсчёта осталось в момент now (0 —
// Enter уже удаляет).
func deleteLeft(since, now time.Time) int {
	left := DeleteWait - now.Sub(since)
	if left <= 0 {
		return 0
	}
	return int((left + time.Second - 1) / time.Second)
}

// deletedMsg — чем кончилось удаление; holders — кто держит файлы.
type deletedMsg struct {
	holders []holder
	err     error
}

// deleteArchive — проверить пароль, закрыть (closeArchive), затереть ключи,
// удалить файл и ссылку ~/Depot.
func deleteArchive(p paths, closeArchive func() doneMsg, pass []byte) deletedMsg {
	file := p.realArchive()
	if err := notTheKey(file, pass); err != nil {
		return deletedMsg{err: err}
	}
	if _, err := passSlot(file, pass); err != nil {
		return deletedMsg{err: err}
	}
	if done := closeArchive(); done.err != nil {
		return deletedMsg{holders: done.holders, err: done.err}
	}
	if _, err := cryptsetup(nil, nil, "erase", "--batch-mode", file); err != nil {
		return deletedMsg{err: err}
	}
	err := os.Remove(file)
	if err == nil && file != p.Archive() && p.exists() {
		err = os.Remove(p.Archive())
	}
	if err != nil {
		return deletedMsg{err: plainf("keys erased, delete the file yourself · %s", tilde(p, file))}
	}
	unlinkDepot(p)
	return deletedMsg{}
}

// openDelete — X на строке delete archive: вопрос, отсчёт и поле пароля.
func (m model) openDelete() (tea.Model, tea.Cmd) {
	m.delAt = time.Now()
	return m.openForm(formDelete)
}

// startDelete — пароль введён, отсчёт прошёл: удалить в фоне.
func (m model) startDelete() (tea.Model, tea.Cmd) {
	pass := m.old.bytes()
	m.dropForm()
	m.begin("deleting")
	u, p := m.u, m.p
	return m, m.jobs.do(func() tea.Msg {
		defer clear(pass)
		lock, err := lockWait(p, "deleting", LockWait)
		if err != nil {
			return deletedMsg{err: err}
		}
		defer lock.Close()
		return deleteArchive(p, func() doneMsg { return closeWith(u, p) }, pass)
	})
}
