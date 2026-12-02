package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"magicos/internal/clock"
)

// Состояние служба держит в файле ~/.local/state/magicos/clock.json
// ($XDG_STATE_HOME, если задан): это не настройки, а то, что служба
// помнит между запусками.

// statePath — где лежит файл состояния.
func statePath() (string, error) {
	dir := os.Getenv("XDG_STATE_HOME")
	if !filepath.IsAbs(dir) {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		dir = filepath.Join(home, ".local", "state")
	}
	return filepath.Join(dir, "magicos", "clock.json"), nil
}

// load читает сохранённое состояние. Файла ещё нет — пустое состояние.
// Файл испорчен — он откладывается рядом как clock.json.bad (чтобы не
// затереть его следующей записью), а служба начинает с пустого.
func load(path string) (clock.State, error) {
	var st clock.State
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return st, nil
	}
	if err != nil {
		return st, err
	}
	if err := json.Unmarshal(data, &st); err != nil || st.Version > clock.StateVersion {
		if err == nil {
			err = fmt.Errorf("version %d is newer than %d", st.Version, clock.StateVersion)
		}
		bad := path + ".bad"
		if rerr := os.Rename(path, bad); rerr != nil {
			return clock.State{}, fmt.Errorf("%s: %w; cannot move it aside: %v", path, err, rerr)
		}
		fmt.Fprintf(os.Stderr, "clockd: %s: %v; moved to %s, starting empty\n", path, err, bad)
		return clock.State{}, nil
	}
	return st, nil
}

// save записывает состояние целиком: сначала во временный файл рядом,
// потом подменяет им старый. Так файл никогда не остаётся записанным
// наполовину, даже если питание пропадёт посреди записи.
func save(path string, st clock.State) error {
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".clock-*.json")
	if err != nil {
		return err
	}
	tmp := f.Name()
	_, err = f.Write(append(data, '\n'))
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp, path)
	}
	if err != nil {
		os.Remove(tmp)
	}
	return err
}
