package main

import (
	"bufio"
	"errors"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

// Список приложений — .desktop-файлы по спецификации freedesktop (Desktop
// Entry Specification 1.5): $XDG_DATA_HOME/applications, потом
// $XDG_DATA_DIRS/*/applications. Утилиты MagicOS — такие же файлы с ключом
// X-MagicOS-Mode.

// NameLang — язык имён приложений: Name[ru], если есть, иначе Name.
const NameLang = "ru"

// Полноэкранные утилиты MagicOS (map, clock, powermenu) помечены ключом
// X-MagicOS-Mode=full: в списке у них метка «full» вместо «app».
// Запускаются они как обычные приложения (map — с Terminal=true, в kitty).
const (
	ModeApp  = ""     // обычное приложение
	ModeFull = "full" // полноэкранная утилита MagicOS
)

// app — приложение из .desktop-файла.
type app struct {
	ID       string   // id файла: «firefox.desktop», «org.gnome.Nautilus.desktop»
	Path     string   // сам файл
	Name     string   // имя для списка: Name[NameLang] или Name
	Search   []string // по чему искать: все Name, GenericName и Keywords
	Exec     []string // команда без кодов %f, %u и т. п.
	Terminal bool     // запускать в терминале
	WMClass  string   // StartupWMClass: класс (app_id) окна приложения
	Mode     string   // ModeApp или ModeFull
}

// env — то, от чего зависит список: папки и окружение. Отдельно, чтобы
// тесты подставляли своё.
type env struct {
	DataHome string   // $XDG_DATA_HOME
	DataDirs []string // $XDG_DATA_DIRS
	Desktops []string // $XDG_CURRENT_DESKTOP
	LookPath func(string) (string, error)
}

// systemEnv — папки и окружение этой сессии, со значениями по умолчанию
// из спецификации XDG Base Directory.
func systemEnv() env {
	e := env{LookPath: exec.LookPath}
	e.DataHome = os.Getenv("XDG_DATA_HOME")
	if e.DataHome == "" {
		if home, err := os.UserHomeDir(); err == nil {
			e.DataHome = filepath.Join(home, ".local/share")
		}
	}
	dirs := os.Getenv("XDG_DATA_DIRS")
	if dirs == "" {
		dirs = "/usr/local/share:/usr/share"
	}
	e.DataDirs = filepath.SplitList(dirs)
	if d := os.Getenv("XDG_CURRENT_DESKTOP"); d != "" {
		e.Desktops = strings.Split(d, ":")
	}
	return e
}

// loadApps читает все .desktop-файлы. Файл с тем же id в папке выше по
// приоритету (пользовательской) перекрывает остальные — даже если он
// скрывает приложение (Hidden=true). Приложения — без скрытых и без тех,
// которых нет в системе (TryExec). Порядок — по алфавиту.
func loadApps(e env) []app {
	var dirs []string
	if e.DataHome != "" {
		dirs = append(dirs, e.DataHome)
	}
	dirs = append(dirs, e.DataDirs...)

	seen := map[string]bool{}
	var apps []app
	for _, d := range dirs {
		root := filepath.Join(d, "applications")
		filepath.WalkDir(root, func(path string, de fs.DirEntry, err error) error {
			if err != nil || de.IsDir() || !strings.HasSuffix(path, ".desktop") {
				return nil
			}
			rel, _ := filepath.Rel(root, path)
			id := strings.ReplaceAll(rel, string(filepath.Separator), "-")
			if seen[id] {
				return nil
			}
			seen[id] = true
			f, err := os.Open(path)
			if err != nil {
				return nil
			}
			defer f.Close()
			if a, ok := parseEntry(f, e, path); ok {
				a.ID = id
				apps = append(apps, a)
			}
			return nil
		})
	}
	sortByName(apps)
	return apps
}

// parseEntry разбирает .desktop-файл path. ok — это приложение, которое
// показывают в меню.
func parseEntry(r io.Reader, e env, path string) (a app, ok bool) {
	keys := readGroup(r, "Desktop Entry")
	if keys["Type"] != "Application" || keys["NoDisplay"] == "true" || keys["Hidden"] == "true" {
		return app{}, false
	}
	if !shownIn(keys, e.Desktops) {
		return app{}, false
	}
	if try := keys["TryExec"]; try != "" {
		if !executable(try, e.LookPath) {
			return app{}, false
		}
	}

	a.Name = unescape(keys["Name"])
	if n := unescape(keys["Name["+NameLang+"]"]); n != "" {
		a.Name = n
	}
	if a.Name == "" {
		return app{}, false
	}
	a.Path = path
	argv, err := parseExec(unescape(keys["Exec"]), keys, a.Name, path)
	if err != nil || len(argv) == 0 {
		return app{}, false
	}
	a.Exec = argv
	a.Terminal = keys["Terminal"] == "true"
	a.WMClass = unescape(keys["StartupWMClass"])
	if keys["X-MagicOS-Mode"] == ModeFull {
		a.Mode = ModeFull
	}

	// Искать — по всем именам на всех языках: набрать можно и «firefox»,
	// и «браузер».
	for k, v := range keys {
		base, _, _ := strings.Cut(k, "[")
		switch base {
		case "Name", "GenericName":
			if s := unescape(v); s != "" {
				a.Search = append(a.Search, s)
			}
		case "Keywords":
			a.Search = append(a.Search, splitList(v)...)
		}
	}
	sortStrings(a.Search) // порядок map случаен, а результат должен быть одинаковым
	return a, true
}

// readGroup — ключи одной группы файла («[Desktop Entry]»). Комментарии и
// пустые строки пропускаются; ключ, встретившийся дважды, — первый.
func readGroup(r io.Reader, group string) map[string]string {
	keys := map[string]string{}
	in := false
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || line[0] == '#' {
			continue
		}
		if line[0] == '[' {
			in = line == "["+group+"]"
			continue
		}
		if !in {
			continue
		}
		k, v, found := strings.Cut(line, "=")
		if !found {
			continue
		}
		k, v = strings.TrimSpace(k), strings.TrimSpace(v)
		if _, dup := keys[k]; !dup {
			keys[k] = v
		}
	}
	return keys
}

// shownIn — показывать ли приложение в этой среде (OnlyShowIn, NotShowIn).
func shownIn(keys map[string]string, desktops []string) bool {
	has := func(list string) bool {
		for _, x := range splitList(list) {
			for _, d := range desktops {
				if strings.EqualFold(x, d) {
					return true
				}
			}
		}
		return false
	}
	if only, ok := keys["OnlyShowIn"]; ok && !has(only) {
		return false
	}
	if not, ok := keys["NotShowIn"]; ok && has(not) {
		return false
	}
	return true
}

// executable — есть ли программа TryExec: полный путь или имя в $PATH.
func executable(prog string, lookPath func(string) (string, error)) bool {
	prog = unescape(prog)
	if filepath.IsAbs(prog) {
		st, err := os.Stat(prog)
		return err == nil && !st.IsDir() && st.Mode()&0o111 != 0
	}
	_, err := lookPath(prog)
	return err == nil
}

// unescape — экранирование значений: \s \n \t \r \\.
func unescape(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] != '\\' || i+1 == len(s) {
			b.WriteByte(s[i])
			continue
		}
		i++
		switch s[i] {
		case 's':
			b.WriteByte(' ')
		case 'n':
			b.WriteByte('\n')
		case 't':
			b.WriteByte('\t')
		case 'r':
			b.WriteByte('\r')
		case '\\':
			b.WriteByte('\\')
		default:
			b.WriteByte('\\')
			b.WriteByte(s[i])
		}
	}
	return b.String()
}

// splitList — значение-список через «;» (Keywords, OnlyShowIn); «\;» —
// точка с запятой внутри элемента.
func splitList(s string) []string {
	var out []string
	var cur strings.Builder
	for i := 0; i < len(s); i++ {
		switch {
		case s[i] == '\\' && i+1 < len(s) && s[i+1] == ';':
			cur.WriteByte(';')
			i++
		case s[i] == ';':
			if t := strings.TrimSpace(unescape(cur.String())); t != "" {
				out = append(out, t)
			}
			cur.Reset()
		default:
			cur.WriteByte(s[i])
		}
	}
	if t := strings.TrimSpace(unescape(cur.String())); t != "" {
		out = append(out, t)
	}
	return out
}

var errExec = errors.New("bad Exec")

// parseExec разбирает Exec (уже без экранирования значения, unescape) в
// аргументы команды по правилам спецификации: аргументы — через пробел,
// в двойных кавычках «\» экранирует ", `, $ и \. Коды полей: файлы и
// адреса (%f %F %u %U) убираются — лаунчер запускает приложение без них;
// %i — значок, %c — имя, %k — сам файл; %% — знак процента; устаревшие
// (%d %D %n %N %v %m) убираются.
func parseExec(s string, keys map[string]string, name, path string) ([]string, error) {
	var args []string
	var cur strings.Builder
	inArg, quoted := false, false
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case quoted && c == '\\' && i+1 < len(s) && strings.IndexByte("\"`$\\", s[i+1]) >= 0:
			cur.WriteByte(s[i+1])
			i++
		case c == '"':
			quoted = !quoted
			inArg = true
		case !quoted && (c == ' ' || c == '\t'):
			if inArg {
				args = append(args, cur.String())
				cur.Reset()
				inArg = false
			}
		default:
			cur.WriteByte(c)
			inArg = true
		}
	}
	if quoted {
		return nil, errExec
	}
	if inArg {
		args = append(args, cur.String())
	}

	var out []string
	for _, a := range args {
		switch a {
		case "%f", "%F", "%u", "%U", "%d", "%D", "%n", "%N", "%v", "%m":
			continue
		case "%i":
			if icon := unescape(keys["Icon"]); icon != "" {
				out = append(out, "--icon", icon)
			}
			continue
		}
		out = append(out, expandCodes(a, keys, name, path))
	}
	return out, nil
}

// expandCodes заменяет коды полей внутри аргумента.
func expandCodes(a string, keys map[string]string, name, path string) string {
	if !strings.Contains(a, "%") {
		return a
	}
	var b strings.Builder
	for i := 0; i < len(a); i++ {
		if a[i] != '%' || i+1 == len(a) {
			b.WriteByte(a[i])
			continue
		}
		i++
		switch a[i] {
		case '%':
			b.WriteByte('%')
		case 'c':
			b.WriteString(name)
		case 'k':
			b.WriteString(path)
		case 'i':
			b.WriteString(unescape(keys["Icon"]))
		}
		// остальные коды (файлы, адреса, устаревшие) — пусто
	}
	return b.String()
}

// sortByName — по алфавиту без учёта регистра; одинаковые имена — по id,
// чтобы порядок не менялся от запуска к запуску.
func sortByName(apps []app) {
	slices.SortStableFunc(apps, func(a, b app) int {
		if c := strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)); c != 0 {
			return c
		}
		return strings.Compare(a.ID, b.ID)
	})
}

func sortStrings(s []string) { slices.Sort(s) }
