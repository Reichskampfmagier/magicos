package main

import (
	"encoding/json"
	"errors"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"time"
)

// Состояние лаунчера переживает перезапуск: JSON в
// ~/.config/magicos/launch.json, как у других утилит (map, intrusive).
// Файл пишется целиком: сначала временный рядом, потом переименование —
// оборванная запись не оставит полфайла.

// ConfFile — файл состояния, от домашней папки.
const ConfFile = ".config/magicos/launch.json"

// NSlots — сколько постоянных слотов: клавиши alt+1 … alt+9, alt+0.
const NSlots = 10

// HalfLife — за столько счёт запусков приложения уменьшается вдвое:
// давние запуски весят меньше недавних.
const HalfLife = 7 * 24 * time.Hour

// state — что запоминается.
type state struct {
	// Slots — id приложений в слотах: [0] — alt+1, …, [9] — alt+0; "" —
	// пустой слот. Места не двигаются: слот меняют только явно.
	Slots [NSlots]string `json:"slots"`
	// Launches — частота запусков (frecency) по id приложения: только для
	// порядка результатов поиска.
	Launches map[string]launches `json:"launches,omitempty"`
}

// launches — счёт запусков на момент At; со временем он затухает.
type launches struct {
	Score float64   `json:"score"`
	At    time.Time `json:"at"`
}

// slotKey — клавиша слота i: 1…9, 0.
func slotKey(i int) string { return string(rune('0' + (i+1)%10)) }

// slotOf — в каком слоте приложение id; -1 — ни в каком.
func (s state) slotOf(id string) int {
	for i, x := range s.Slots {
		if x != "" && x == id {
			return i
		}
	}
	return -1
}

// pin кладёт приложение id в слот i. Если оно уже было в другом слоте, тот
// освобождается: одно приложение — один слот. Прежнее приложение слота i
// из слотов уходит.
func (s *state) pin(id string, i int) {
	if j := s.slotOf(id); j >= 0 {
		s.Slots[j] = ""
	}
	s.Slots[i] = id
}

// unpin освобождает слот приложения id.
func (s *state) unpin(id string) {
	if j := s.slotOf(id); j >= 0 {
		s.Slots[j] = ""
	}
}

// score — счёт запусков приложения id в момент now.
func (s state) score(id string, now time.Time) float64 {
	l, ok := s.Launches[id]
	if !ok {
		return 0
	}
	return l.Score * decay(now.Sub(l.At))
}

// launched — приложение id запустили в момент now: к затухшему счёту
// прибавляется единица.
func (s *state) launched(id string, now time.Time) {
	if s.Launches == nil {
		s.Launches = map[string]launches{}
	}
	s.Launches[id] = launches{Score: s.score(id, now) + 1, At: now}
}

// decay — во сколько раз уменьшился счёт за время age.
func decay(age time.Duration) float64 {
	if age <= 0 {
		return 1
	}
	return math.Pow(0.5, float64(age)/float64(HalfLife))
}

func statePath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ConfFile), nil
}

// loadState читает состояние. Файла нет — пустое: слоты пустые.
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

// save записывает состояние атомарно.
func (s state) save() error {
	path, err := statePath()
	if err != nil {
		return err
	}
	return writeAtomic(path, s)
}

func writeAtomic(path string, v any) error {
	data, err := json.MarshalIndent(v, "", "\t")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".launch-*.json")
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
