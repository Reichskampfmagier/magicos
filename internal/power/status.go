package power

import (
	"encoding/json"
	"os"
	"path/filepath"
	"time"
)

// Отсчёт автосна для экрана входа: сторож (power-conf autosleep-watch) раз
// в секунду пишет, когда компьютер уснёт, экран входа (greeter) это
// показывает. Каталог создаёт systemd (RuntimeDirectory в службах автосна)
// и убирает, когда служба остановлена: нет файла — автосна нет.

// AutosleepStatusPath — файл отсчёта.
const AutosleepStatusPath = "/run/magicos-autosleep/status.json"

// statusStale — файл старше этого — сторож не работает.
const statusStale = 3 * time.Second

// AutosleepStatus — отсчёт автосна. Время — мс от эпохи.
type AutosleepStatus struct {
	At      int64 `json:"at"`       // когда записано
	SleepAt int64 `json:"sleep_at"` // когда уснёт; 0 — отсчёта нет (кто-то вошёл)
	After   int64 `json:"after"`    // весь отсчёт, мс
	Held    bool  `json:"held"`     // сон сейчас запрещён (обновление и т. п.)
}

// NewAutosleepStatus — отсчёт в момент now по сторожу w.
func NewAutosleepStatus(now time.Time, w *IdleWatch, held bool) AutosleepStatus {
	s := AutosleepStatus{At: now.UnixMilli(), After: w.After.Milliseconds(), Held: held}
	if left, ok := w.Left(now); ok {
		s.SleepAt = now.Add(left).UnixMilli()
	}
	return s
}

// WriteAutosleepStatus — записать отсчёт целиком (через временный файл).
func WriteAutosleepStatus(path string, s AutosleepStatus) error {
	b, err := json.Marshal(s)
	if err != nil {
		return err
	}
	tmp := filepath.Join(filepath.Dir(path), ".status.tmp")
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// ReadAutosleepStatus — отсчёт в момент now. ok — отсчёт идёт: файл
// свежий и в нём есть время сна.
func ReadAutosleepStatus(path string, now time.Time) (s AutosleepStatus, ok bool) {
	b, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(b, &s) != nil {
		return AutosleepStatus{}, false
	}
	if now.Sub(time.UnixMilli(s.At)) > statusStale || s.SleepAt == 0 || s.After <= 0 {
		return AutosleepStatus{}, false
	}
	return s, true
}
