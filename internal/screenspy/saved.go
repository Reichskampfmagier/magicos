package screenspy

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

// StateFile — последнее сохранённое (для строки «last saved» в сводке), в
// ~/.local/state/magicos. Это не настройка: пропал файл — пропала строка.
const StateFile = ".local/state/magicos/screenspy.json"

// Saved — последний сохранённый файл.
type Saved struct {
	Kind string    `json:"kind"` // replay, recording, screenshot
	Path string    `json:"path"`
	Time time.Time `json:"time"`
}

// Kind по типу из gpu-screen-recorder (-sc передаёт «replay» или «regular»).
func KindOf(gsrType string) string {
	switch gsrType {
	case "replay":
		return "replay"
	case "screenshot":
		return "screenshot"
	default:
		return "recording"
	}
}

func statePath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, StateFile), nil
}

// SaveLast — запомнить последнее сохранённое.
func SaveLast(s Saved) error {
	path, err := statePath()
	if err != nil {
		return err
	}
	b, err := json.Marshal(s)
	if err != nil {
		return err
	}
	return WriteFile(path, append(b, '\n'))
}

// LoadLast — последнее сохранённое; ничего ещё не сохраняли — нулевое.
func LoadLast() (Saved, error) {
	path, err := statePath()
	if err != nil {
		return Saved{}, err
	}
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return Saved{}, nil
	}
	if err != nil {
		return Saved{}, err
	}
	var s Saved
	err = json.Unmarshal(b, &s)
	return s, err
}
