package main

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
)

// Настройки — как у других утилит: JSON в ~/.config/magicos. Только то,
// где нет имён из базы: ширины и видимость панелей. Всё, что раскрывает
// содержимое базы (раскрытые папки, вкладки, журнал отмены), будет жить
// внутри архива, в .lagezentrum/.

// ConfFile — файл настроек, от домашней папки.
const ConfFile = ".config/magicos/lagezentrum.json"

// settings — что запоминается между запусками. Нулевое значение — как при
// первом запуске: дерево видно, ширина по умолчанию.
type settings struct {
	TreeW    int  `json:"treeWidth,omitempty"` // ширина дерева; 0 — TreeWDef
	HideTree bool `json:"hideTree,omitempty"`  // дерево спрятано (меню Alt+V)
	Write    bool `json:"write,omitempty"`     // режим write; false — read (Ctrl+I, appmode.go)

	// Сортировка дерева (Ctrl+S, sort.go): ключ ("" — по имени) и обратный
	// ли порядок (Shift) — относительно порядка ключа по умолчанию.
	TreeSort string `json:"treeSort,omitempty"`
	TreeRev  bool   `json:"treeReverse,omitempty"`

	// Где база (экран первого входа, setup.go): StoreArkan — в архиве
	// arkancrypt, StoreFolder — в папке Folder (полный путь); "" — базу
	// ещё не создавали.
	Store  string `json:"store,omitempty"`
	Folder string `json:"folder,omitempty"`
}

func confPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ConfFile), nil
}

// loadSettings читает настройки. Файла нет — настройки по умолчанию.
func loadSettings() (settings, error) {
	var s settings
	path, err := confPath()
	if err != nil {
		return s, err
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	return s, json.Unmarshal(data, &s)
}

// save записывает настройки.
func (s settings) save() error {
	path, err := confPath()
	if err != nil {
		return err
	}
	data, err := json.MarshalIndent(s, "", "\t")
	if err != nil {
		return err
	}
	return writeFile(path, append(data, '\n'))
}

// writeFile записывает файл атомарно: временный рядом, потом
// переименование — оборванная запись не оставит полфайла.
func writeFile(path string, data []byte) error { return writeFileMode(path, data, 0o644) }

// writeFileMode — записать файл целиком: во временный рядом и
// переименованием, с правами perm.
func writeFileMode(path string, data []byte, perm os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp.Name(), perm); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
