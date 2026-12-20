package main

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
)

// fileHas — в заметке n.md базы уже s.
func fileHas(s string) func(model) bool {
	return func(m model) bool {
		data, _ := os.ReadFile(filepath.Join(m.base, "n.md"))
		return strings.Contains(string(data), s)
	}
}

func inode(t *testing.T, path string) uint64 {
	t.Helper()
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return fi.Sys().(*syscall.Stat_t).Ino
}

// Пауза в наборе — текст сохранён: файл заменён целиком (новый файл на
// месте старого), права прежние, временных файлов нет, вставка не
// прервана, предупреждений о «файл изменился» нет — и при следующем
// сохранении тоже.
func TestNvimAutosave(t *testing.T) {
	lv := newLive(t, "первая\n", 90, 12)
	lv.pump("текст", screenHas("первая"))
	note := filepath.Join(lv.m.base, "n.md")
	before := inode(t, note)

	lv.typ(ctrlI)
	lv.typ(txt("раз ")...)
	start := time.Now()
	lv.pump("сохранено после паузы", fileHas("раз первая"))
	if d := time.Since(start); d < AutosaveDelay/2 {
		t.Errorf("сохранено через %v — без паузы", d)
	}
	if inode(t, note) == before {
		t.Error("файл переписан поверх, а не заменён целиком")
	}
	if fi, _ := os.Stat(note); fi.Mode().Perm() != 0o600 { // newLive создаёт 0600
		t.Errorf("права %v, want 0600", fi.Mode().Perm())
	}
	if lv.luaResult("return vim.bo.modified") != false || lv.m.scr.mode != "insert" {
		t.Errorf("после сохранения: modified=%v mode=%s", lv.luaResult("return vim.bo.modified"), lv.m.scr.mode)
	}

	lv.typ(txt("два ")...)
	lv.pump("второе сохранение", fileHas("раз два первая"))
	lv.settle()
	for _, bad := range []string{"WARNING", "W11", "changed", "E13"} {
		if frameHas(bad)(lv.m) {
			t.Errorf("на экране %q", bad)
		}
	}
	entries, _ := os.ReadDir(lv.m.base)
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), "~") {
			t.Errorf("остался временный файл %s", e.Name())
		}
	}
}

// Окно потеряло фокус — сохранено сразу, без паузы.
func TestNvimSaveOnBlur(t *testing.T) {
	lv := newLive(t, "первая\n", 90, 12)
	lv.pump("текст", screenHas("первая"))
	lv.typ(ctrlI)
	lv.typ(txt("фокус ")...)
	lv.pump("набрано", screenHas("фокус первая"))
	lv.update(tea.BlurMsg{})
	start := time.Now()
	lv.pump("сохранено при уходе фокуса", fileHas("фокус первая"))
	if d := time.Since(start); d > AutosaveDelay/2 {
		t.Errorf("сохранено через %v — не сразу", d)
	}
}

// kill -9: Neovim убит без предупреждения — сохранённое через паузу на
// месте.
func TestNvimKilled(t *testing.T) {
	lv := newLive(t, "первая\n", 90, 12)
	lv.pump("текст", screenHas("первая"))
	lv.typ(ctrlI)
	lv.typ(txt("убит ")...)
	lv.pump("сохранено", fileHas("убит первая"))
	pid := lv.luaResult("return vim.fn.getpid()")
	var p int
	switch v := pid.(type) {
	case int64:
		p = int(v)
	case uint64:
		p = int(v)
	}
	syscall.Kill(p, syscall.SIGKILL)
	data, _ := os.ReadFile(filepath.Join(lv.m.base, "n.md"))
	if string(data) != "убит первая\n" {
		t.Errorf("после kill -9: %q", data)
	}
}

// Запись не удалась (папка только для чтения) — ошибка словом, старый
// файл цел, временного нет.
func TestNvimSaveFails(t *testing.T) {
	lv := newLive(t, "первая\n", 90, 12)
	lv.pump("текст", screenHas("первая"))
	os.Chmod(lv.m.base, 0o500)
	t.Cleanup(func() { os.Chmod(lv.m.base, 0o700) })
	lv.typ(ctrlI)
	lv.typ(txt("нет ")...)
	lv.pump("ошибка", frameHas("E212"))
	data, _ := os.ReadFile(filepath.Join(lv.m.base, "n.md"))
	if string(data) != "первая\n" {
		t.Errorf("старый файл: %q", data)
	}
	entries, _ := os.ReadDir(lv.m.base)
	if len(entries) != 2 { // n.md и .lagezentrum
		t.Errorf("в базе %d записей", len(entries))
	}
}

// Архив закрыли во время набора: на месте базы — пустая точка
// монтирования. Neovim туда ничего не пишет (ни по паузе, ни при
// завершении), Lagezentrum замечает пропажу базы, завершает Neovim и
// сбрасывает файл. Сохранённое до закрытия — в архиве.
func TestNvimBaseClosed(t *testing.T) {
	lv := newLive(t, "первая\n", 90, 12)
	lv.pump("текст", screenHas("первая"))
	base := lv.m.base
	lv.typ(ctrlI)
	lv.typ(txt("сохранено ")...)
	lv.pump("сохранено", fileHas("сохранено первая"))

	// «Отмонтировали»: архив — в сторону, на месте — пустая папка.
	archive := base + ".archive"
	if err := os.Rename(base, archive); err != nil {
		t.Fatal(err)
	}
	os.Mkdir(base, 0o700)
	lv.typ(txt("после ")...)
	lv.wait(AutosaveDelay + 300*time.Millisecond)
	pid := lv.luaResult("return vim.fn.getpid()")

	ed := lv.m.ed
	lv.update(baseCheckMsg{})
	if lv.m.open || lv.m.ed != nil || lv.m.file != "" {
		t.Fatalf("база пропала, а редактор открыт: open=%v file=%q", lv.m.open, lv.m.file)
	}
	select {
	case <-ed.done:
	case <-time.After(2 * time.Second):
		t.Fatal("Neovim не завершился")
	}
	lv.settle()
	if entries, _ := os.ReadDir(base); len(entries) != 0 {
		t.Errorf("в пустую точку монтирования записано: %v", entries)
	}
	if data, _ := os.ReadFile(filepath.Join(archive, "n.md")); string(data) != "сохранено первая\n" {
		t.Errorf("в архиве: %q", data)
	}
	var p int
	switch v := pid.(type) {
	case int64:
		p = int(v)
	case uint64:
		p = int(v)
	}
	if p > 0 && syscall.Kill(p, 0) == nil {
		t.Error("процесс Neovim жив")
	}
}
