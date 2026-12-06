package main

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
)

// Закрепы (alt+f) — записи, которые не уходят из истории и не стираются
// очисткой (alt+r). cliphist закрепов не умеет и при очистке стирает свою
// базу целиком, поэтому закреплённое хранится отдельно, с содержимым:
// ~/.config/magicos/clip.json, как состояние других утилит. Порядок —
// свой (alt+↑/↓). Файл пишется целиком: временный рядом, потом
// переименование.

// ConfFile — файл закрепов, от домашней папки.
const ConfFile = ".config/magicos/clip.json"

// pin — закреплённая запись.
type pin struct {
	Text    string `json:"text,omitempty"` // текст
	Data    []byte `json:"data,omitempty"` // картинка (в файле — base64)
	Mime    string `json:"mime,omitempty"` // тип картинки для wl-copy
	Preview string `json:"preview"`        // как запись выглядела в истории: по нему же она узнаётся там
}

// content — содержимое закрепа.
func (p pin) content() []byte {
	if p.Data != nil {
		return p.Data
	}
	return []byte(p.Text)
}

// newPin — закреп из записи истории e с содержимым data.
func newPin(e entry, data []byte) pin {
	p := pin{Preview: e.Preview, Mime: e.Mime}
	if e.Image {
		p.Data = data
	} else {
		p.Text = string(data)
	}
	return p
}

type state struct {
	Pins []pin `json:"pins"`
}

func statePath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ConfFile), nil
}

// loadState читает закрепы. Файла нет — закрепов нет.
func loadState() (state, error) {
	var s state
	path, err := statePath()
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

// save записывает закрепы атомарно. Права — только владельцу: в буфер
// копируют и личное.
func (s state) save() error {
	path, err := statePath()
	if err != nil {
		return err
	}
	data, err := json.MarshalIndent(s, "", "\t")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".clip-*.json") // CreateTemp — права 0600
	if err != nil {
		return err
	}
	if _, err := tmp.Write(append(data, '\n')); err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	return nil
}
