package main

import (
	"errors"
	"fmt"
	"os"
	"time"
)

// errNothingToUndo — отменять нечего.
var errNothingToUndo = errors.New("nothing to undo")

// opEntry — одна отменяемая операция: desc коротко (для сводки),
// check проверяет, что мир не изменился с момента операции,
// undo возвращает всё, как было.
type opEntry struct {
	desc  string
	check func() error
	undo  func() error
}

// journal — стек операций для Ctrl+Z. Живёт в модели, только в памяти:
// с закрытием проводника исчезает (хранение между запусками — открытый
// вопрос автора).
type journal struct {
	entries []opEntry
}

func (j *journal) push(e opEntry) { j.entries = append(j.entries, e) }

// undoLast — отменить последнюю операцию. Пусто → errNothingToUndo;
// check не прошёл → причина словами, запись остаётся в журнале
// (можно попробовать снова, исправив причину); undo прошёл → запись снята.
//
// Многофайловая операция отменяется целиком: она пишется в журнал одной
// записью, и её undo отменяет все части сразу.
func (j *journal) undoLast() error {
	e, ok := j.peek()
	if !ok {
		return errNothingToUndo
	}
	if err := undoEntry(e); err != nil {
		return err
	}
	j.pop()
	return nil
}

// peek — последняя запись (не снимая).
func (j *journal) peek() (opEntry, bool) {
	if len(j.entries) == 0 {
		return opEntry{}, false
	}
	return j.entries[len(j.entries)-1], true
}

// pop — снять последнюю запись.
func (j *journal) pop() {
	if len(j.entries) > 0 {
		j.entries = j.entries[:len(j.entries)-1]
	}
}

// undoEntry — проверить и отменить запись (журнал не трогает: так это
// можно делать в фоне, а снять запись — потом, в модели).
func undoEntry(e opEntry) error {
	if e.check != nil {
		if err := e.check(); err != nil {
			return fmt.Errorf("cannot undo %q: %w", e.desc, err)
		}
	}
	if err := e.undo(); err != nil {
		return fmt.Errorf("undo %q: %w", e.desc, err)
	}
	return nil
}

// statCheck — файл на месте, размер и время изменения как в снимке.
func statCheck(path string, size int64, mtime time.Time) error {
	st, err := os.Stat(path)
	if err != nil {
		return err
	}
	if st.Size() != size {
		return fmt.Errorf("%s: size changed", path)
	}
	if !st.ModTime().Equal(mtime) {
		return fmt.Errorf("%s: modified time changed", path)
	}
	return nil
}

// goneCheck — файла там нет.
func goneCheck(path string) error {
	_, err := os.Lstat(path)
	if err == nil {
		return fmt.Errorf("%s: unexpectedly exists", path)
	}
	if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}
