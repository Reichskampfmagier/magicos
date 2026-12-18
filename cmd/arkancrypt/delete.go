package main

import (
	"errors"
	"os"
	"path/filepath"
	"time"

	tea "charm.land/bubbletea/v2"

	"magicos/internal/polkit"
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
//  4. файл архива удаляется, ссылка ~/Depot — тоже, если она наша.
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
func deleteArchive(p paths, closeArchive func() (archState, error), pass []byte) deletedMsg {
	archive := p.Archive()
	if looksLikeKey(pass) {
		return deletedMsg{err: errKeyAsPass}
	}
	if _, err := passSlot(archive, pass); err != nil {
		return deletedMsg{err: err}
	}
	if s, err := closeArchive(); err != nil {
		msg := deletedMsg{err: err}
		if errors.Is(err, errBusy) {
			msg.holders = holders(s.Mount)
		}
		return msg
	}
	if _, err := cryptsetup(nil, nil, "erase", "--batch-mode", archive); err != nil {
		return deletedMsg{err: err}
	}
	if err := os.Remove(archive); err != nil {
		return deletedMsg{err: err}
	}
	unlinkDepot(p)
	return deletedMsg{}
}

// closeWith — закрыть архив, как F: через агент polkit, если он есть.
func closeWith(u udisks, p paths, agent *polkit.Agent) func() (archState, error) {
	return func() (s archState, err error) {
		do := func() error {
			s, err = u.close(p)
			return nil
		}
		if agent != nil {
			agent.With(do)
		} else {
			do()
		}
		return s, err
	}
}

// unlinkDepot — убрать ~/Depot, если это наша ссылка на архив; чужое не
// трогаем.
func unlinkDepot(p paths) {
	if cur, err := os.Readlink(p.Depot()); err == nil && cur == filepath.Join(p.MountLink(), "depot") {
		os.Remove(p.Depot())
	}
}

// openDelete — X на строке delete archive: вопрос, отсчёт и поле пароля.
func (m model) openDelete() (tea.Model, tea.Cmd) {
	m.status = ""
	mm, cmd := m.openForm(formDelete)
	m = mm.(model)
	m.delAt = time.Now()
	return m, cmd
}

// startDelete — пароль введён, отсчёт прошёл: удалить в фоне.
func (m model) startDelete() (tea.Model, tea.Cmd) {
	pass := m.old.bytes()
	m.dropForm()
	m.status, m.working = "", "deleting"
	u, p, agent := m.u, m.p, m.agent
	run := func() tea.Msg {
		defer clear(pass)
		lock, err := lockState(p, "deleting")
		if err != nil {
			return deletedMsg{err: err}
		}
		defer lock.Close()
		return deleteArchive(p, closeWith(u, p, agent), pass)
	}
	return m, tea.Batch(run, m.tick())
}
