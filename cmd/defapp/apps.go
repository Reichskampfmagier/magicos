package main

// Приложения — .desktop-файлы из XDG-каталогов: $XDG_DATA_HOME и
// $XDG_DATA_DIRS (пользовательские важнее системных). В список выбора
// берём все Type=Application, кроме скрытых совсем (Hidden): спрятанные
// из меню (NoDisplay) тоже видны — выбрать приложение нужно уметь с
// первого раза.

import (
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// NameLang — язык имён приложений, как у лаунчера.
const NameLang = "ru"

// appInfo — приложение для списка выбора.
type appInfo struct{ ID, Name string }

// appList — отсортированный список выбора и имена приложений по id.
type appList struct {
	apps  []appInfo
	names map[string]string
}

func appDirs() []string {
	var dirs []string
	if h := os.Getenv("XDG_DATA_HOME"); h != "" {
		dirs = append(dirs, h)
	} else if home, err := os.UserHomeDir(); err == nil {
		dirs = append(dirs, filepath.Join(home, ".local", "share"))
	}
	d := os.Getenv("XDG_DATA_DIRS")
	if d == "" {
		d = "/usr/local/share:/usr/share"
	}
	dirs = append(dirs, filepath.SplitList(d)...)
	return dirs
}

func loadAppList() appList { return loadAppListFrom(appDirs()) }

func loadAppListFrom(dirs []string) appList {
	l := appList{names: map[string]string{}}
	seen := map[string]bool{}
	for _, dir := range dirs {
		root := filepath.Join(dir, "applications")
		filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(d.Name(), ".desktop") {
				return nil // каталога нет или это не desktop-файл
			}
			id := d.Name()
			if seen[id] {
				return nil // уже найден в каталоге повыше
			}
			name, typ, hidden := parseDesktop(path)
			if typ != "Application" || hidden {
				return nil
			}
			seen[id] = true
			if name == "" {
				name = id
			}
			l.names[id] = name
			l.apps = append(l.apps, appInfo{ID: id, Name: name})
			return nil
		})
	}
	sort.Slice(l.apps, func(i, j int) bool {
		if a, b := strings.ToLower(l.apps[i].Name), strings.ToLower(l.apps[j].Name); a != b {
			return a < b
		}
		return l.apps[i].ID < l.apps[j].ID
	})
	return l
}

// parseDesktop — имя, Type и Hidden из .desktop-файла. Имя: сначала на
// языке NameLang, иначе обычное; нет ни того, ни другого — имя не задано
// (вызов подставит id).
func parseDesktop(path string) (name, typ string, hidden bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", "", false
	}
	in := false
	for _, ln := range strings.Split(string(data), "\n") {
		ln = strings.TrimSpace(ln)
		if strings.HasPrefix(ln, "[") {
			in = ln == "[Desktop Entry]"
			continue
		}
		if !in || ln == "" || strings.HasPrefix(ln, "#") {
			continue
		}
		k, v, ok := strings.Cut(ln, "=")
		if !ok {
			continue
		}
		k, v = strings.TrimSpace(k), strings.TrimSpace(v)
		switch k {
		case "Type":
			typ = v
		case "Hidden":
			hidden = v == "true"
		case "Name[" + NameLang + "]":
			name = v
		case "Name":
			if name == "" {
				name = v
			}
		}
	}
	return
}
