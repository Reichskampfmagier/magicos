package main

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
)

// Секрет — текст и имена из базы: их не должно быть нигде вне архива.
const (
	secretText = "секретный-текст-lz"
	secretName = "тайная-заметка"
	secretDir  = "тайная-папка"
)

// leaks — что лежит в root, кроме allowed (пути от root): файлы — все;
// папки — только непустые сами по себе не в счёт. Заодно — файлы, где
// встречается секрет.
func leaks(t *testing.T, root string, allowed map[string]bool) []string {
	t.Helper()
	var bad []string
	filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || path == root {
			return nil
		}
		rel, _ := filepath.Rel(root, path)
		for _, s := range []string{secretName, secretDir, secretText} {
			if strings.Contains(rel, s) {
				bad = append(bad, rel+" (имя из базы)")
			}
		}
		if d.IsDir() {
			return nil
		}
		if data, err := os.ReadFile(path); err == nil {
			for _, s := range []string{secretText, secretName, secretDir} {
				if strings.Contains(string(data), s) {
					bad = append(bad, rel+" (содержит «"+s+"»)")
				}
			}
		}
		if !allowed[rel] {
			bad = append(bad, rel)
		}
		return nil
	})
	return bad
}

// Ничего вне архива: сессия редактирования с HOME, XDG_* и TMPDIR,
// подменёнными на пустые временные папки. Набор и автосохранение, смена
// режима, новая папка и заметка, копия, поиск, копирование строк, отмена,
// закрытие файла, выход. После неё там нет ничего, кроме настроек панелей
// (в них — ни имён, ни текста), а в /tmp — следов заметок.
func TestNothingOutside(t *testing.T) {
	start := time.Now()
	sysTmp := os.TempDir()       // настоящий /tmp — до подмены TMPDIR
	lv := newLive(t, "", 90, 14) // окружение: HOME и XDG_* — пустые временные
	lv.m.ed.stop()
	envRoot := filepath.Dir(os.Getenv("HOME"))
	tmpdir := filepath.Join(envRoot, "TMPDIR")
	os.Mkdir(tmpdir, 0o700)
	t.Setenv("TMPDIR", tmpdir)

	// База — как у программы: служебная папка, заметка в папке; рабочая
	// папка — как у программы ($XDG_RUNTIME_DIR/lagezentrum).
	base := filepath.Join(t.TempDir(), "база")
	if err := createBase(base, false); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(base, secretName+".md"), []byte(secretText+" первая\n"), 0o600)
	cwd, err := workDir()
	if err != nil {
		t.Fatal(err)
	}
	lv.m = lv.m.baseClosed()
	lv.m.envBase, lv.m.cwd = base, cwd
	lv.m.out = &sender{send: func(msg tea.Msg) { lv.msgs <- msg }}
	lv.update(baseCheckMsg{})
	lv.pump("база открыта", screenHas(secretText))
	enter := tea.KeyPressMsg{Code: tea.KeyEnter}

	// read: поиск, копирование строк (регистры), команды.
	lv.typ(txt("/первая")...)
	lv.typ(enter)
	lv.typ(txt("yyp")...)
	lv.settle()

	// write: набор, пауза — автосохранение; отмена; снова набор.
	lv.typ(ctrlI)
	lv.typ(txt(secretText + " набрано ")...)
	lv.pump("автосохранение", func(m model) bool {
		data, _ := os.ReadFile(filepath.Join(base, secretName+".md"))
		return strings.Contains(string(data), "набрано")
	})
	lv.typ(ctrlI) // read — заодно сохраняются настройки
	lv.typ(txt("u")...)
	lv.settle()

	// Новая папка и заметка, копия заметки.
	os.Mkdir(filepath.Join(base, secretDir), 0o700)
	lv.command("w " + secretDir + "/" + secretName + "-копия.md")
	lv.command("e " + secretDir + "/" + secretName + "-2.md")
	lv.pump("новая заметка", func(m model) bool { return strings.HasSuffix(m.file, secretName+"-2.md") })
	lv.typ(ctrlI)
	lv.typ(txt(secretText + " во второй")...)
	lv.pump("вторая сохранена", func(m model) bool {
		data, _ := os.ReadFile(filepath.Join(base, secretDir, secretName+"-2.md"))
		return strings.Contains(string(data), "во второй")
	})
	lv.typ(ctrlI)
	lv.command("q")
	lv.pump("закрыта", func(m model) bool { return m.file == "" })

	// Выход — как в main: сохранить, остановить Neovim.
	ed := lv.m.ed
	ed.save()
	ed.stop()
	select {
	case <-ed.done:
	case <-time.After(2 * time.Second):
		t.Fatal("Neovim не завершился")
	}
	lv.m.ed = nil
	time.Sleep(200 * time.Millisecond) // Neovim убирает за собой

	// Подменённые папки: только настройки панелей.
	home := os.Getenv("HOME")
	allowed := map[string]bool{ConfFile: true}
	for _, b := range leaks(t, home, allowed) {
		t.Errorf("в HOME: %s", b)
	}
	for _, k := range []string{"XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_STATE_HOME", "XDG_CACHE_HOME", "XDG_RUNTIME_DIR", "TMPDIR"} {
		for _, b := range leaks(t, os.Getenv(k), nil) {
			t.Errorf("в %s: %s", k, b)
		}
	}
	if _, err := os.Stat(filepath.Join(home, ConfFile)); err != nil {
		t.Error("настройки не сохранились — проверка неполная")
	}

	// /tmp: ни одного нового файла со следами заметок (кроме своих
	// временных папок теста — там база).
	own := filepath.Dir(base)
	filepath.WalkDir(sysTmp, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return fs.SkipDir
		}
		if strings.HasPrefix(path, envRoot) || strings.HasPrefix(path, own) || strings.HasPrefix(path, filepath.Dir(own)) {
			if d.IsDir() && path != sysTmp {
				return fs.SkipDir
			}
			return nil
		}
		info, err := d.Info()
		if err != nil || d.IsDir() || info.ModTime().Before(start) || info.Size() > 1<<20 {
			return nil
		}
		if strings.Contains(path, secretName) || strings.Contains(path, secretDir) {
			t.Errorf("в /tmp имя из базы: %s", path)
		}
		if data, err := os.ReadFile(path); err == nil && strings.Contains(string(data), secretText) {
			t.Errorf("в /tmp текст из базы: %s", path)
		}
		return nil
	})
}
