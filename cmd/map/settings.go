package main

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
)

// Настройки и последнее состояние карты переживают перезапуск: JSON в
// ~/.config/magicos/map.json, как у других утилит (intrusive). Файл
// пишется целиком: сначала временный рядом, потом переименование —
// оборванная запись не оставит полфайла.

// ConfFile — файл настроек, от домашней папки.
const ConfFile = ".config/magicos/map.json"

// settings — что запоминается между запусками. Нулевое значение —
// как при первом запуске: все панели видны.
type settings struct {
	HideTop     bool   `json:"hideTop"`              // верхний блок спрятан (меню V)
	HideObjects bool   `json:"hideObjects"`          // панель objects спрятана (меню V)
	View        *view  `json:"view,omitempty"`       // последний вид; nil — ещё не открывали
	TileURL     string `json:"tileURL,omitempty"`    // свой сервер тайлов {z}/{x}/{y}; "" — OSM
	ImageryURL  string `json:"imageryURL,omitempty"` // свой адрес снимков {z}/{y}/{x}; "" — Esri с ключом (imagery.go)
	RegionsDir  string `json:"regions,omitempty"`    // папка скачанных областей; "" — по умолчанию (vecsource.go)
	Emph        int    `json:"emphasis"`             // акцент карты (E): 0 normal, 1 rail, 2 roads
	Canvas      string `json:"canvas,omitempty"`     // открытый холст (C); "" — нет
	ObjSort     string `json:"objectSort,omitempty"` // сортировка панели objects (S); "" — custom
	CloudMax    int    `json:"cloudMax,omitempty"`   // порог облачности Sentinel, %; 0 — CloudMaxDef
	Mode        string `json:"mode,omitempty"`       // режим карты (R, modeNames); "" — hybrid
	Imagery     string `json:"imagery,omitempty"`    // источник снимков (R, imageryNames); "" — первый

	HideNames []string `json:"hideNames,omitempty"` // выключенные группы подписей (меню N, nameGroups)
}

// namesShown — какие группы подписей включены.
func (s settings) namesShown() [nNames]bool {
	var on [nNames]bool
	for i, g := range nameGroups {
		on[i] = !slices.Contains(s.HideNames, g.name)
	}
	return on
}

// toggleNames — включить или выключить группу подписей i.
func (s *settings) toggleNames(i int) {
	n := nameGroups[i].name
	if j := slices.Index(s.HideNames, n); j >= 0 {
		s.HideNames = slices.Delete(slices.Clone(s.HideNames), j, j+1)
		if len(s.HideNames) == 0 {
			s.HideNames = nil // как после чтения файла
		}
	} else {
		s.HideNames = append(slices.Clone(s.HideNames), n)
	}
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

// writeFile записывает файл атомарно: временный рядом, потом переименование.
func writeFile(path string, data []byte) error {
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
	if err := os.Chmod(tmp.Name(), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
