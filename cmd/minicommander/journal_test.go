package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestJournalEmpty(t *testing.T) {
	var j journal
	err := j.undoLast()
	if err == nil || !strings.Contains(err.Error(), "nothing to undo") {
		t.Fatalf("empty journal: %v", err)
	}
}

func TestJournalUndo(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "a.txt")
	if err := os.WriteFile(f, []byte("data"), 0o644); err != nil {
		t.Fatal(err)
	}
	var j journal

	// операция «удаление»: check — оригинала нет, undo — возвращает файл
	j.push(opEntry{
		desc:  "deleted a.txt",
		check: func() error { return goneCheck(f) },
		undo:  func() error { return os.WriteFile(f, []byte("data"), 0o644) },
	})
	if err := os.Remove(f); err != nil {
		t.Fatal(err)
	}
	if err := j.undoLast(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(f)
	if err != nil || string(data) != "data" {
		t.Fatalf("after undo: %q err %v", data, err)
	}
	if len(j.entries) != 0 {
		t.Fatalf("entry not removed: %d", len(j.entries))
	}
}

func TestJournalCheckRefusal(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "a.txt")
	if err := os.WriteFile(f, []byte("data"), 0o644); err != nil {
		t.Fatal(err)
	}
	var j journal
	st, err := os.Stat(f)
	if err != nil {
		t.Fatal(err)
	}
	j.push(opEntry{
		desc:  "renamed a.txt",
		check: func() error { return statCheck(f, st.Size(), st.ModTime()) },
		undo:  func() error { return nil },
	})
	// внешнее изменение файла
	if err := os.WriteFile(f, []byte("changed externally, longer"), 0o644); err != nil {
		t.Fatal(err)
	}
	err = j.undoLast()
	if err == nil {
		t.Fatal("expected refusal after external change")
	}
	if len(j.entries) != 1 {
		t.Fatalf("entry must stay after refusal: %d", len(j.entries))
	}
	// файл не тронут отменой
	if data, rerr := os.ReadFile(f); rerr != nil || string(data) != "changed externally, longer" {
		t.Fatalf("file damaged by refusal: %q err %v", data, rerr)
	}
}

func TestJournalLIFO(t *testing.T) {
	var j journal
	var order []string
	j.push(opEntry{desc: "first", undo: func() error { order = append(order, "first"); return nil }})
	j.push(opEntry{desc: "second", undo: func() error { order = append(order, "second"); return nil }})
	if err := j.undoLast(); err != nil {
		t.Fatal(err)
	}
	if err := j.undoLast(); err != nil {
		t.Fatal(err)
	}
	if len(order) != 2 || order[0] != "second" || order[1] != "first" {
		t.Fatalf("order %v", order)
	}
	if err := j.undoLast(); err == nil || !errors.Is(err, errNothingToUndo) {
		t.Fatalf("want nothing-to-undo error, got %v", err)
	}
}
