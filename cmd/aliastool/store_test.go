package main

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func fileOf(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// TestParseAliases — кавычки снимаются, чужие строки игнорируются;
// имена парсятся мягко (любое без пробела и '='), порядок — по файлу.
func TestParseAliases(t *testing.T) {
	data := []byte("alias ls='ls --color=auto'\nalias qwen4=\"$HOME/bin/q.sh\"\nalias bare=echo hi\n  alias ind='x'\n# comment\nalias foo-bar='y'\n")
	got := parseAliases(data)
	want := []entry{
		{name: "ls", value: "ls --color=auto", line: 1},
		{name: "qwen4", value: "$HOME/bin/q.sh", line: 2},
		{name: "bare", value: "echo hi", line: 3},
		{name: "ind", value: "x", line: 4},
		{name: "foo-bar", value: "y", line: 6},
	}
	if len(got) != len(want) {
		t.Fatalf("parseAliases: got %d entries %+v, want %d", len(got), got, len(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("entry %d: got %+v, want %+v", i, got[i], want[i])
		}
	}
}

// TestParseAliasesEmptyValue — «alias foo=» — запись с пустым значением.
func TestParseAliasesEmptyValue(t *testing.T) {
	got := parseAliases([]byte("alias foo=\n"))
	if len(got) != 1 || got[0].name != "foo" || got[0].value != "" || got[0].line != 1 {
		t.Fatalf("got %+v", got)
	}
}

// TestUnquoteRoundTrip — значение переживает quoteValue → unquoteValue
// и через парсер строки: повторные правки не накапливают escape-последовательности.
func TestUnquoteRoundTrip(t *testing.T) {
	for _, v := range []string{"echo hi", "echo 'a b'", `echo "x"`, "$HOME/bin/q.sh", "a'b'c", "", "a b  c"} {
		if got := unquoteValue(quoteValue(v)); got != v {
			t.Errorf("quoteValue(%q) → %q", v, got)
		}
		line := []byte("alias x=" + quoteValue(v) + "\n")
		got := parseAliases(line)
		if len(got) != 1 || got[0].value != v {
			t.Errorf("parse(quote(%q)): %+v", v, got)
		}
	}
}

// TestValidName — имя алиаса: идентификатор шелла.
func TestValidName(t *testing.T) {
	for _, ok := range []string{"qwen4", "_x", "foo_bar", "a1", "A"} {
		if !validName(ok) {
			t.Errorf("validName(%q) = false", ok)
		}
	}
	for _, bad := range []string{"", "foo-bar", "1abc", "foo bar", "foo=x", "фук", "a.b"} {
		if validName(bad) {
			t.Errorf("validName(%q) = true", bad)
		}
	}
}

// TestStorePath — путь к rc-файлу по $SHELL: bash → .bashrc, zsh → .zshrc,
// прочее и пустое — ошибка.
func TestStorePath(t *testing.T) {
	t.Setenv("HOME", "/home/x")
	for _, tc := range []struct{ shell, want string }{
		{"/bin/bash", "/home/x/.bashrc"},
		{"bash", "/home/x/.bashrc"},
		{"/bin/zsh", "/home/x/.zshrc"},
	} {
		t.Setenv("SHELL", tc.shell)
		p, err := storePath()
		if err != nil || p != tc.want {
			t.Errorf("SHELL=%q: path %q err %v, want %q", tc.shell, p, err, tc.want)
		}
	}
	for _, shell := range []string{"/bin/fish", "", "/usr/bin/sh"} {
		t.Setenv("SHELL", shell)
		if _, err := storePath(); err == nil {
			t.Errorf("SHELL=%q: must be an error", shell)
		}
	}
}

// TestLoadStoreMissing — нет файла: пустое хранилище, без ошибки.
func TestLoadStoreMissing(t *testing.T) {
	s, err := loadStore(filepath.Join(t.TempDir(), "nope"))
	if err != nil {
		t.Fatal(err)
	}
	if len(s.entries()) != 0 {
		t.Fatalf("entries: %+v", s.entries())
	}
}

// TestAddCreatesBlock — чужие строки сохраняются байт-в-байт, блок
// дописывается в конец файла.
func TestAddCreatesBlock(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".bashrc")
	writeTestFile(t, path, "alias ls='ls --color=auto'\n")
	s, err := loadStore(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.add("qwen4", "$HOME/bin/q.sh"); err != nil {
		t.Fatal(err)
	}
	if err := s.save(); err != nil {
		t.Fatal(err)
	}
	want := "alias ls='ls --color=auto'\n# magicos alias: start\nalias qwen4='$HOME/bin/q.sh'\n# magicos alias: end\n"
	if got := fileOf(t, path); got != want {
		t.Fatalf("file:\n%q\nwant:\n%q", got, want)
	}
}

// TestAddDuplicate — дубль имени отклоняется, файл не меняется.
func TestAddDuplicate(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".bashrc")
	writeTestFile(t, path, "alias foo='1'\n")
	s, err := loadStore(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.add("foo", "2"); !errors.Is(err, ErrExists) {
		t.Fatalf("add duplicate: err = %v", err)
	}
	if err := s.save(); err != nil {
		t.Fatal(err)
	}
	if got, want := fileOf(t, path), "alias foo='1'\n"; got != want {
		t.Fatalf("file:\n%q\nwant:\n%q", got, want)
	}
}

// TestSetInPlace — set меняет ровно ту строку, на которую указывает выбор.
func TestSetInPlace(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".bashrc")
	writeTestFile(t, path, "alias a='1'\nalias b='2'\nalias c='3'\n")
	s, err := loadStore(path)
	if err != nil {
		t.Fatal(err)
	}
	ents := s.entries()
	s.set(ents[1], "new value")
	if err := s.save(); err != nil {
		t.Fatal(err)
	}
	want := "alias a='1'\nalias b='new value'\nalias c='3'\n"
	if got := fileOf(t, path); got != want {
		t.Fatalf("file:\n%q\nwant:\n%q", got, want)
	}
}

// TestBlockInMiddle — блок в середине файла: set и remove правят на месте,
// блок не переезжает.
func TestBlockInMiddle(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".bashrc")
	writeTestFile(t, path, "alias first='1'\n# magicos alias: start\nalias in1='1'\nalias in2='2'\n# magicos alias: end\nalias last='3'\n")
	s, err := loadStore(path)
	if err != nil {
		t.Fatal(err)
	}
	ents := s.entries()
	if len(ents) != 4 {
		t.Fatalf("entries: %+v", ents)
	}
	s.set(ents[1], "changed") // первая строка блока
	if err := s.save(); err != nil {
		t.Fatal(err)
	}
	want := "alias first='1'\n# magicos alias: start\nalias in1='changed'\nalias in2='2'\n# magicos alias: end\nalias last='3'\n"
	if got := fileOf(t, path); got != want {
		t.Fatalf("file:\n%q\nwant:\n%q", got, want)
	}
}

// TestRemoveLastKillsBlock — удаление последнего алиаса блока убирает
// и маркеры: файл возвращается к прежнему виду.
func TestRemoveLastKillsBlock(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".bashrc")
	writeTestFile(t, path, "alias first='1'\n# magicos alias: start\nalias only='x'\n# magicos alias: end\nalias last='3'\n")
	s, err := loadStore(path)
	if err != nil {
		t.Fatal(err)
	}
	ents := s.entries()
	s.remove(ents[1]) // единственный алиас блока
	if err := s.save(); err != nil {
		t.Fatal(err)
	}
	want := "alias first='1'\nalias last='3'\n" // блок ушёл вместе с маркерами
	if got := fileOf(t, path); got != want {
		t.Fatalf("file:\n%q\nwant:\n%q", got, want)
	}
}

// TestStaleLineSafe — номер строки может устареть: сохранение не прошло,
// строки в памяти сдвинулись, а список на экране остался прежним. Повторное
// remove/set по устаревшему номеру не должны трогать чужую строку.
func TestStaleLineSafe(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".bashrc")
	writeTestFile(t, path, "alias a='1'\nalias b='2'\nalias c='3'\n")
	s, err := loadStore(path)
	if err != nil {
		t.Fatal(err)
	}
	ents := s.entries()
	stale := ents[0] // a, строка 1
	s.remove(stale)  // a убран, b и c сдвинулись вверх
	s.remove(stale)  // номер устарел: на строке 1 теперь b — удаляться ничего не должно
	s.set(stale, "x")
	if err := s.save(); err != nil {
		t.Fatal(err)
	}
	want := "alias b='2'\nalias c='3'\n"
	if got := fileOf(t, path); got != want {
		t.Fatalf("file:\n%q\nwant:\n%q", got, want)
	}
}

// TestSaveKeepsForeignLines — файл без завершающего перевода строки и
// с дублями имён: save оставляет остальное как есть, права сохраняются.
func TestSaveKeepsForeignLines(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".bashrc")
	writeTestFile(t, path, "alias dup='1'\nalias dup='2'\n# note")
	if err := os.Chmod(path, 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := loadStore(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(s.entries()) != 2 { // дубли видны обеими строками
		t.Fatalf("entries: %+v", s.entries())
	}
	if err := s.save(); err != nil {
		t.Fatal(err)
	}
	want := "alias dup='1'\nalias dup='2'\n# note\n" // завершающий \n добавлен (как у defapp)
	if got := fileOf(t, path); got != want {
		t.Fatalf("file:\n%q\nwant:\n%q", got, want)
	}
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode: %v", fi.Mode().Perm())
	}
}

// TestEnsureHookCreatesBlock — блока нет: блок из одной строки подключения
// в конец файла, чужие строки как есть; повторный вызов ничего не меняет.
func TestEnsureHookCreatesBlock(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".bashrc")
	writeTestFile(t, path, "alias ls='ls --color=auto'\n")
	s, err := loadStore(path)
	if err != nil {
		t.Fatal(err)
	}
	if !s.ensureHook() {
		t.Fatal("ensureHook: changed = false, want true")
	}
	if s.ensureHook() {
		t.Fatal("second ensureHook: changed = true, want false")
	}
	if err := s.save(); err != nil {
		t.Fatal(err)
	}
	want := "alias ls='ls --color=auto'\n# magicos alias: start\n" + hookLine + "\n# magicos alias: end\n"
	if got := fileOf(t, path); got != want {
		t.Fatalf("file:\n%q\nwant:\n%q", got, want)
	}
	if n := len(s.entries()); n != 1 { // строка подключения — не алиас
		t.Fatalf("entries: %+v", s.entries())
	}
}

// TestEnsureHookMissingFile — файла нет: появляется файл из одного блока.
func TestEnsureHookMissingFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".bashrc")
	s, err := loadStore(path)
	if err != nil {
		t.Fatal(err)
	}
	if !s.ensureHook() {
		t.Fatal("changed = false")
	}
	if err := s.save(); err != nil {
		t.Fatal(err)
	}
	want := "# magicos alias: start\n" + hookLine + "\n# magicos alias: end\n"
	if got := fileOf(t, path); got != want {
		t.Fatalf("file:\n%q\nwant:\n%q", got, want)
	}
}

// TestEnsureHookExistingBlock — блок с алиасами: строка встаёт первой в нём;
// уже стоит (даже с отступом) — второй раз не дописывается.
func TestEnsureHookExistingBlock(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".bashrc")
	writeTestFile(t, path, "alias first='1'\n# magicos alias: start\nalias in='x'\n# magicos alias: end\nalias last='3'\n")
	s, err := loadStore(path)
	if err != nil {
		t.Fatal(err)
	}
	if !s.ensureHook() {
		t.Fatal("changed = false")
	}
	if err := s.save(); err != nil {
		t.Fatal(err)
	}
	want := "alias first='1'\n# magicos alias: start\n" + hookLine + "\nalias in='x'\n# magicos alias: end\nalias last='3'\n"
	if got := fileOf(t, path); got != want {
		t.Fatalf("file:\n%q\nwant:\n%q", got, want)
	}

	writeTestFile(t, path, "# magicos alias: start\nalias in='x'\n  "+hookLine+"\n# magicos alias: end\n")
	s, err = loadStore(path)
	if err != nil {
		t.Fatal(err)
	}
	if s.ensureHook() {
		t.Fatal("hook already in block: changed = true")
	}
}

// TestEnsureHookOutsideBlock — строка подключения вне блока не считается:
// блок — свой, строка ставится в него.
func TestEnsureHookOutsideBlock(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".bashrc")
	writeTestFile(t, path, hookLine+"\n")
	s, err := loadStore(path)
	if err != nil {
		t.Fatal(err)
	}
	if !s.ensureHook() {
		t.Fatal("changed = false")
	}
}

// TestHookKeepsBlock — удаление последнего алиаса не убирает блок, пока в нём
// строка подключения; новый алиас встаёт после неё.
func TestHookKeepsBlock(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".bashrc")
	writeTestFile(t, path, "# magicos alias: start\n"+hookLine+"\nalias only='x'\n# magicos alias: end\n")
	s, err := loadStore(path)
	if err != nil {
		t.Fatal(err)
	}
	s.remove(s.entries()[0])
	if err := s.add("next", "y"); err != nil {
		t.Fatal(err)
	}
	if err := s.save(); err != nil {
		t.Fatal(err)
	}
	want := "# magicos alias: start\n" + hookLine + "\nalias next='y'\n# magicos alias: end\n"
	if got := fileOf(t, path); got != want {
		t.Fatalf("file:\n%q\nwant:\n%q", got, want)
	}
}

// TestSaveKeepsSymlink — rc-файл — ссылка: сохранение пишет в файл, на который
// она указывает, а ссылка остаётся ссылкой.
func TestSaveKeepsSymlink(t *testing.T) {
	dir := t.TempDir()
	real := filepath.Join(dir, "dotfiles", "bashrc")
	writeTestFile(t, real, "alias a='1'\n")
	link := filepath.Join(dir, ".bashrc")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	s, err := loadStore(link)
	if err != nil {
		t.Fatal(err)
	}
	s.ensureHook()
	if err := s.save(); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Lstat(link)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode()&os.ModeSymlink == 0 {
		t.Fatal("link replaced by a regular file")
	}
	want := "alias a='1'\n# magicos alias: start\n" + hookLine + "\n# magicos alias: end\n"
	if got := fileOf(t, real); got != want {
		t.Fatalf("file:\n%q\nwant:\n%q", got, want)
	}
}
