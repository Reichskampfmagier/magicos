package main

// Хранилище связей — ~/.config/mimeapps.list (XDG): файл хранится строка
// за строкой, при сохранении переписывается только раздел [Default
// Applications], остальное остаётся как есть. В спецификации раздел
// зовётся «[Default Application]» (единственное число), на практике же
// большинство инструментов пишет «[Default Applications]»: при чтении
// признаём оба написания, при записи сохраняем то, что было в файле.
//
// В файле ключи — MIME-типы (text/plain), на экране показываем расширения
// (txt): перевод делает mimeMap по системным таблицам типов.

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// defaultHeader — заголовок раздела для создаваемого файла: написание из
// практики, каким его пишут системные инструменты.
const defaultHeader = "[Default Applications]"

// mimeEntry — одна связь: MIME-тип (или что ввели сами) → приложение.
type mimeEntry struct{ key, value string }

// secLine — строка внутри раздела: либо связь (e — её номер в entries),
// либо что-то другое (комментарий, пустая строка) — хранится как есть.
type secLine struct {
	text string
	e    int // -1 у строк, не являющихся связями
}

// mimeStore — mimeapps.list.
type mimeStore struct {
	path    string
	pre     []string // строки до раздела, как есть
	post    []string // строки после раздела, как есть
	header  string   // строка-заголовок раздела
	body    []secLine
	entries []mimeEntry
	mode    fs.FileMode // права, которые сохраняем при записи
}

func storePath() (string, error) {
	dir := os.Getenv("XDG_CONFIG_HOME")
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		dir = filepath.Join(home, ".config")
	}
	return filepath.Join(dir, "mimeapps.list"), nil
}

func isDefaultHeader(line string) bool {
	switch strings.ToLower(strings.TrimSpace(line)) {
	case "[default application]", "[default applications]":
		return true
	}
	return false
}

// loadStore читает файл. Нет файла — пустое хранилище: он будет создан
// при первом сохранении.
func loadStore(path string) (*mimeStore, error) {
	s := &mimeStore{path: path, header: defaultHeader, mode: 0o644}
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
	head := -1
	for i, ln := range lines {
		if isDefaultHeader(ln) {
			head = i
			s.header = strings.TrimSpace(ln)
			break
		}
	}
	if head < 0 {
		s.pre = lines // раздела нет — при сохранении дописываем его в конец
		return s, nil
	}
	end := len(lines)
	for i := head + 1; i < len(lines); i++ {
		if strings.HasPrefix(strings.TrimSpace(lines[i]), "[") {
			end = i
			break
		}
	}
	s.pre, s.post = lines[:head], lines[end:]
	for _, ln := range lines[head+1 : end] {
		sl := secLine{text: ln, e: -1}
		if k, v, ok := strings.Cut(ln, "="); ok {
			if k = strings.TrimSpace(k); k != "" {
				sl.e = len(s.entries)
				s.entries = append(s.entries, mimeEntry{key: k, value: strings.TrimSpace(v)})
			}
		}
		s.body = append(s.body, sl)
	}
	return s, nil
}

// set — связь: существующую заменить, новой дописать в конец раздела.
func (s *mimeStore) set(key, value string) {
	for i := range s.entries {
		if s.entries[i].key != key {
			continue
		}
		s.entries[i].value = value
		for j := range s.body {
			if s.body[j].e == i {
				s.body[j].text = key + "=" + value
			}
		}
		return
	}
	s.entries = append(s.entries, mimeEntry{key, value})
	s.body = append(s.body, secLine{text: key + "=" + value, e: len(s.entries) - 1})
}

// remove — убрать связь; сообщает ли что-то нашли.
func (s *mimeStore) remove(key string) bool {
	for i := range s.entries {
		if s.entries[i].key != key {
			continue
		}
		s.entries = append(s.entries[:i], s.entries[i+1:]...)
		body := s.body[:0]
		for _, sl := range s.body {
			switch {
			case sl.e == i: // строка связи уходит
				continue
			case sl.e > i:
				sl.e--
			}
			body = append(body, sl)
		}
		s.body = body
		return true
	}
	return false
}

// save — записывает файл: временный файл в том же каталоге, затем
// переименование (неполный файл не остаётся), права — как у исходного.
func (s *mimeStore) save() error {
	var out []string
	out = append(out, s.pre...)
	out = append(out, s.header)
	for _, sl := range s.body {
		out = append(out, sl.text)
	}
	out = append(out, s.post...)

	dir := filepath.Dir(s.path)
	f, err := os.CreateTemp(dir, ".mimeapps.list.*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp) // при неудаче временный файл убирается; при успехе он уже переименован
	if _, err := f.WriteString(strings.Join(out, "\n") + "\n"); err != nil {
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

// firstApp — первое приложение из значения: значение может быть списком
// через «;», первое и есть приложение по умолчанию.
func firstApp(value string) string {
	for _, p := range strings.Split(value, ";") {
		if p = strings.TrimSpace(p); p != "" {
			return p
		}
	}
	return ""
}

// mimeMap — перевод между расширениями и MIME-типами по системным
// таблицам: /usr/share/mime/globs2 (основная, с весами) и /etc/mime.types.
// Ввод (расширение → MIME) берётся из globs2; показ (MIME → расширение) —
// из mime.types: порядок его расширений общепринятый (image/jpeg: jpg,
// jpeg, jpe, jfif), а в globs2 порядок алфавитный — первое там расширение
// бывает случайным (jfif). Чего в mime.types нет — первое из globs2.
type mimeMap struct {
	extToMime map[string]string
	mimeToExt map[string]string
}

func loadMimeMap() mimeMap {
	return loadMimeMapFrom("/usr/share/mime/globs2", "/etc/mime.types")
}

func loadMimeMapFrom(globs2, types string) mimeMap {
	mm := mimeMap{extToMime: map[string]string{}, mimeToExt: map[string]string{}}
	weight := map[string]int{}     // расширение → вес из globs2
	globExt := map[string]string{} // mime → первое расширение из globs2 (для показа)
	// globs2: «вес:mime:*.ext», по одному glob в строке; glob с двоеточиями
	// — всё, что после второго двоеточия.
	if data, err := os.ReadFile(globs2); err == nil {
		for _, ln := range strings.Split(string(data), "\n") {
			parts := strings.SplitN(ln, ":", 3)
			if len(parts) < 3 {
				continue
			}
			w, err := strconv.Atoi(parts[0])
			if err != nil || parts[1] == "" {
				continue
			}
			if !strings.HasPrefix(parts[2], "*.") {
				continue
			}
			ext := strings.ToLower(parts[2][2:])
			if ext == "" || strings.ContainsAny(ext, "*?[\\") {
				continue
			}
			if old, ok := weight[ext]; !ok || w > old {
				weight[ext] = w
				mm.extToMime[ext] = parts[1]
			}
			if _, ok := globExt[parts[1]]; !ok {
				globExt[parts[1]] = ext // запас для показа, если mime.types молчит
			}
		}
	}
	// mime.types: «mime ext1 ext2 …» — первое расширение и есть
	// общепринятое; остальное — запас для extToMime, чего в globs2 нет.
	if data, err := os.ReadFile(types); err == nil {
		for _, ln := range strings.Split(string(data), "\n") {
			if strings.HasPrefix(ln, "#") {
				continue
			}
			f := strings.Fields(ln)
			if len(f) < 2 {
				continue
			}
			mime, first := f[0], ""
			for _, e := range f[1:] {
				if e = strings.ToLower(strings.TrimPrefix(e, ".")); e == "" {
					continue
				}
				if _, ok := mm.extToMime[e]; !ok {
					mm.extToMime[e] = mime
				}
				if first == "" {
					first = e
				}
			}
			if first != "" {
				mm.mimeToExt[mime] = first
			}
		}
	}
	for mime, ext := range globExt { // чего в mime.types нет — показываем первым из globs2
		if _, ok := mm.mimeToExt[mime]; !ok {
			mm.mimeToExt[mime] = ext
		}
	}
	return mm
}

// toType — как показывать ключ из файла: если для этого MIME в таблицах
// есть расширение — показываем его, иначе сам ключ (x-scheme-handler/…
// и то, что ввели сами).
func (mm mimeMap) toType(key string) string {
	if e, ok := mm.mimeToExt[key]; ok {
		return e
	}
	return key
}

// toMime — во что превращается введённое в поле добавления: строка с «/»
// — MIME-тип (строчными, как есть), иначе расширение: точка отрезается,
// переводится в строчные, ищется в таблицах; не найдено — как ввели.
func (mm mimeMap) toMime(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	if strings.Contains(s, "/") {
		return strings.ToLower(s)
	}
	s = strings.ToLower(strings.TrimPrefix(s, "."))
	if m, ok := mm.extToMime[s]; ok {
		return m
	}
	return s
}
