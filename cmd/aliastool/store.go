package main

// Хранилище алиасов — rc-файл шелла входа (~/.bashrc или ~/.zshrc).
// Файл хранится строка за строкой; сохранение атомарное (временный файл +
// переименование), права — как у исходного. Свои алиасы утилита держит в
// блоке-маркерах; чужие строки остаются как есть.

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// Маркеры блока: свои алиасы утилита держит между ними; блок виден
// в файле и выкидывается вручную.
const (
	blockStart = "# magicos alias: start"
	blockEnd   = "# magicos alias: end"
)

// hookLine — подключение оболочки MagicOS (функция ex и что появится потом).
// Живёт первой строкой блока; ставит её ensureHook (aliastool --ensure при
// каждом входе в сеанс). Нет файла (пакет удалён) — строка ничего не делает.
const hookLine = "[ -r /usr/share/magicos/shellrc ] && . /usr/share/magicos/shellrc"

// ErrExists — алиас с таким именем уже есть.
var ErrExists = errors.New("exists")

// entry — одно определение алиаса в файле. line — 1-based номер строки
// (правка и удаление бьют именно в неё).
type entry struct {
	name  string
	value string
	line  int
}

var (
	// aliasRe — строка «alias имя=значение»; имя парсится мягко (любое
	// без пробела и '='), чтобы показывать то, что есть в файле, даже
	// если утилита такое имя создать не даст.
	aliasRe = regexp.MustCompile(`^\s*alias\s+([^=\s]+)=(.*)$`)
	// nameRe — имя, которое утилита готова создать: идентификатор шелла.
	nameRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
)

// validName — можно ли это имя использовать в поле ввода утилиты.
func validName(name string) bool { return nameRe.MatchString(name) }

// parseAliases — определения алиасов из содержимого файла, по порядку строк.
func parseAliases(data []byte) []entry {
	var out []entry
	for i, ln := range strings.Split(string(data), "\n") {
		m := aliasRe.FindStringSubmatch(ln)
		if m == nil {
			continue
		}
		out = append(out, entry{name: m[1], value: unquoteValue(m[2]), line: i + 1})
	}
	return out
}

// unquoteValue — значение из файла: внешние кавычки ('...' или "...")
// снимаются; идиома вложенной одинарной кавычки разворачивается в кавычку.
func unquoteValue(raw string) string {
	if len(raw) >= 2 && raw[0] == '\'' && raw[len(raw)-1] == '\'' {
		return strings.ReplaceAll(raw[1:len(raw)-1], `'\''`, "'")
	}
	if len(raw) >= 2 && raw[0] == '"' && raw[len(raw)-1] == '"' {
		return raw[1 : len(raw)-1]
	}
	return raw
}

// quoteValue — значение для записи в файл: всегда в одинарных кавычках,
// вложенные одинарные экранируются идиомой: закрыть, экранировать, открыть.
func quoteValue(value string) string {
	return "'" + strings.ReplaceAll(value, "'", `'\''`) + "'"
}

// storePath — rc-файл шелла входа по $SHELL.
func storePath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	switch filepath.Base(os.Getenv("SHELL")) {
	case "bash":
		return filepath.Join(home, ".bashrc"), nil
	case "zsh":
		return filepath.Join(home, ".zshrc"), nil
	}
	return "", fmt.Errorf("unsupported shell: %q", os.Getenv("SHELL"))
}

// store — rc-файл: путь, строки, права.
type store struct {
	path  string
	lines []string
	mode  fs.FileMode
}

// loadStore читает файл. Нет файла — пустое хранилище: блок появится
// при первом сохранении.
func loadStore(path string) (*store, error) {
	// rc-файл — ссылка (dotfiles в своём каталоге): пишем в сам файл, иначе
	// переименование при сохранении заменило бы ссылку обычным файлом.
	if real, err := filepath.EvalSymlinks(path); err == nil {
		path = real
	}
	s := &store{path: path, mode: 0o644}
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	if fi, err := os.Stat(path); err == nil {
		s.mode = fi.Mode().Perm()
	}
	lines := strings.Split(string(data), "\n")
	if n := len(lines); n > 0 && lines[n-1] == "" {
		lines = lines[:n-1] // завершающий перевод строки — не строка
	}
	s.lines = lines
	return s, nil
}

// entries — определения алиасов текущего содержимого файла.
func (s *store) entries() []entry {
	return parseAliases([]byte(strings.Join(s.lines, "\n")))
}

// findBlock — первый блок маркеров: индексы start и end в lines.
func findBlock(lines []string) (start, end int, ok bool) {
	for i, ln := range lines {
		if strings.TrimSpace(ln) != blockStart {
			continue
		}
		for j := i + 1; j < len(lines); j++ {
			if strings.TrimSpace(lines[j]) == blockEnd {
				return i, j, true
			}
		}
		return -1, -1, false // start без end — блока нет
	}
	return -1, -1, false
}

// aliasLine — строка определения для записи в файл.
func aliasLine(e entry) string {
	return "alias " + e.name + "=" + quoteValue(e.value)
}

// add — новый алиас: дубль имени отклоняется (ErrExists); блок есть —
// строка встаёт перед end-маркером, блока нет — три строки в конец файла.
func (s *store) add(name, value string) error {
	for _, e := range s.entries() {
		if e.name == name {
			return ErrExists
		}
	}
	e := entry{name: name, value: value}
	if _, end, ok := findBlock(s.lines); ok {
		s.lines = slices.Insert(s.lines, end, aliasLine(e))
		return nil
	}
	s.lines = append(s.lines, blockStart, aliasLine(e), blockEnd)
	return nil
}

// ensureHook — в блоке есть hookLine: блок есть — строка встаёт первой в нём,
// блока нет — блок из одной этой строки в конец файла. Уже стоит — ничего не
// меняется, и changed = false: файл тогда не перезаписывается.
func (s *store) ensureHook() (changed bool) {
	start, end, ok := findBlock(s.lines)
	if !ok {
		s.lines = append(s.lines, blockStart, hookLine, blockEnd)
		return true
	}
	for _, ln := range s.lines[start+1 : end] {
		if strings.TrimSpace(ln) == hookLine {
			return false
		}
	}
	s.lines = slices.Insert(s.lines, start+1, hookLine)
	return true
}

// aliasAt — на строке idx именно этот алиас. Номер строки может устареть
// (сохранение не прошло, строки сдвинулись), поэтому мутации сверяют имя,
// а не верят номеру вслепую.
func (s *store) aliasAt(idx int, name string) bool {
	m := aliasRe.FindStringSubmatch(s.lines[idx])
	return m != nil && m[1] == name
}

// set — заменить значение алиаса ровно на его строке; строка не та —
// ничего не меняем.
func (s *store) set(e entry, value string) {
	idx := e.line - 1
	if idx < 0 || idx >= len(s.lines) || !s.aliasAt(idx, e.name) {
		return
	}
	e.value = value
	s.lines[idx] = aliasLine(e)
}

// remove — убрать строку алиаса; если это был последний алиас блока,
// блок уходит вместе с маркерами. Строка не та — ничего не убираем.
func (s *store) remove(e entry) {
	idx := e.line - 1
	if idx < 0 || idx >= len(s.lines) || !s.aliasAt(idx, e.name) {
		return
	}
	inBlock := false
	if start, end, ok := findBlock(s.lines); ok && idx > start && idx < end {
		inBlock = true
	}
	s.lines = slices.Delete(s.lines, idx, idx+1)
	if !inBlock {
		return
	}
	if start, end, ok := findBlock(s.lines); ok && end == start+1 {
		s.lines = slices.Delete(s.lines, start, end+1) // оба маркера
	}
}

// save — записывает файл: временный файл в том же каталоге, затем
// переименование (неполный файл не остаётся), права — как у исходного.
func (s *store) save() error {
	dir := filepath.Dir(s.path)
	f, err := os.CreateTemp(dir, "."+filepath.Base(s.path)+".*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp) // при неудаче временный файл убирается; при успехе он уже переименован
	if _, err := f.WriteString(strings.Join(s.lines, "\n") + "\n"); err != nil {
		f.Close()
		return err
	}
	if err := f.Chmod(s.mode); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}
