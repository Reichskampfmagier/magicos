package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Журнал отмены (Ctrl+Z) — как в ex, но хранится в базе
// (.lagezentrum/journal.json): в нём имена из базы, и он переживает
// перезапуск. Запись — одно действие пользователя; в ней шаги, отмена
// идёт по ним с конца. Перед отменой шага проверяется, что всё на месте:
// иначе отмена отказывает словом, а запись остаётся.
//
// Корзина хранит только то, что есть в журнале: запись старше JournalMax
// забывается — и её файлы стираются из корзины насовсем (sweepTrash).
// Удалить пять файлов одним действием — одна запись: они уйдут из корзины
// вместе, через JournalMax действий.

// JournalFile — журнал, от корня базы.
const JournalFile = MarkerDir + "/journal.json"

// JournalMax — сколько последних действий можно отменить.
const JournalMax = 100

var errNothingToUndo = errors.New("nothing to undo")

// Виды шагов.
const (
	opCreate = "create" // создан To (файл или папка)
	opMove   = "move"   // From переименован или перенесён в To
	opTrash  = "trash"  // From убран в корзину под именем Trash
)

// step — шаг действия. Пути — от корня базы.
type step struct {
	Op    string `json:"op"`
	From  string `json:"from,omitempty"`
	To    string `json:"to,omitempty"`
	Trash string `json:"trash,omitempty"`
}

// record — одно действие пользователя.
type record struct {
	Steps []step    `json:"steps"`
	Time  time.Time `json:"time"`
}

type journalData struct {
	Records []record `json:"records"`
}

func loadJournal(base string) (journalData, error) {
	var j journalData
	data, err := os.ReadFile(filepath.Join(base, JournalFile))
	if errors.Is(err, os.ErrNotExist) {
		return j, nil
	}
	if err != nil {
		return j, err
	}
	return j, json.Unmarshal(data, &j)
}

func (j journalData) save(base string) error {
	data, err := json.Marshal(j)
	if err != nil {
		return err
	}
	return writeFileMode(filepath.Join(base, JournalFile), data, 0o600)
}

// journalPush — записать действие в журнал базы. Старше JournalMax —
// забываются.
func journalPush(base string, steps ...step) error {
	j, err := loadJournal(base)
	if err != nil {
		j = journalData{} // битый журнал не мешает работать
	}
	broken := err != nil
	j.Records = append(j.Records, record{Steps: steps, Time: time.Now()})
	if n := len(j.Records); n > JournalMax {
		j.Records = j.Records[n-JournalMax:]
	}
	if err := j.save(base); err != nil {
		return err
	}
	if broken {
		return nil // прежний журнал не прочитался: корзину не трогаем, вдруг он нужен
	}
	return sweepTrash(base, j)
}

// sweepTrash — стереть из корзины насовсем всё, на что журнал не
// ссылается.
func sweepTrash(base string, j journalData) error {
	keep := map[string]bool{}
	for _, r := range j.Records {
		for _, s := range r.Steps {
			if s.Op == opTrash {
				keep[s.Trash] = true
			}
		}
	}
	files, info := filepath.Join(base, TrashDir, "files"), filepath.Join(base, TrashDir, "info")
	var first error
	note := func(err error) {
		if err != nil && first == nil {
			first = err
		}
	}
	list, _ := os.ReadDir(files)
	for _, e := range list {
		if !keep[e.Name()] {
			note(os.RemoveAll(filepath.Join(files, e.Name()))) // ссылку — саму, не то, куда ведёт
		}
	}
	list, _ = os.ReadDir(info)
	for _, e := range list {
		if name, ok := strings.CutSuffix(e.Name(), ".trashinfo"); !ok || !keep[name] {
			note(os.Remove(filepath.Join(info, e.Name())))
		}
	}
	return first
}

// journalUndo — отменить последнее действие. Отменилось — запись снята;
// ответ — отменённые шаги. Не вышло — запись остаётся (можно исправить
// причину и отменить снова); уже отменённые шаги этой записи из неё
// убираются.
func journalUndo(base string) ([]step, error) {
	j, err := loadJournal(base)
	if err != nil {
		return nil, err
	}
	if len(j.Records) == 0 {
		return nil, errNothingToUndo
	}
	last := &j.Records[len(j.Records)-1]
	var done []step
	for len(last.Steps) > 0 {
		s := last.Steps[len(last.Steps)-1]
		if err := undoStep(base, s); err != nil {
			if len(done) > 0 {
				j.save(base)
			}
			return done, fmt.Errorf("cannot undo: %w", err)
		}
		done = append(done, s)
		last.Steps = last.Steps[:len(last.Steps)-1]
	}
	j.Records = j.Records[:len(j.Records)-1]
	if err := j.save(base); err != nil {
		return done, err
	}
	return done, sweepTrash(base, j)
}

// undoStep — отменить шаг. Созданное удаляется, только пока оно пустое
// (пустой файл, пустая папка): в корзину ему нельзя — её записи в
// журнале не будет, а написанное в нём не пропадёт без следа.
func undoStep(base string, s step) error {
	switch s.Op {
	case opCreate:
		p, err := basePath(base, s.To)
		if err != nil {
			return err
		}
		st, err := os.Lstat(p)
		if err != nil {
			return fmt.Errorf("%s: %w", s.To, errGone)
		}
		if st.IsDir() {
			if list, err := os.ReadDir(p); err != nil || len(list) > 0 {
				return fmt.Errorf("%s: not empty", s.To)
			}
		} else if st.Size() > 0 || !st.Mode().IsRegular() {
			return fmt.Errorf("%s: not empty", s.To)
		}
		return os.Remove(p)
	case opMove:
		return moveIn(base, s.To, s.From)
	case opTrash:
		return restoreItem(base, s.Trash, s.From)
	}
	return fmt.Errorf("unknown step %q", s.Op)
}
