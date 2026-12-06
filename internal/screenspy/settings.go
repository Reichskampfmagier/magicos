// Package screenspy — общее утилиты screenspy: настройки, команды
// gpu-screen-recorder для повтора и записи, мониторы из sway и состояние
// служб в systemd.
//
// Что включено, живёт в systemd: повтор монитора — это включённая служба
// magicos-replay@<монитор>, запись — работающая magicos-record@<монитор>.
// В файле настроек — только параметры: кадры, битрейт, длина буфера, звук,
// папки и клавиши.
package screenspy

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// ConfDir — каталог настроек MagicOS в домашнем каталоге (как у layouttool).
const ConfDir = ".config/magicos"

// ConfFile — файл настроек screenspy в ConfDir.
const ConfFile = "screenspy.json"

// Settings — параметры screenspy. Пустая папка — папка по умолчанию
// (из xdg-user-dir), пустая клавиша — клавиша по умолчанию.
type Settings struct {
	Shots  Shots             `json:"screenshots"`
	Record Record            `json:"recording"`
	Replay Replay            `json:"replay"`
	Keys   map[Action]string `json:"keys,omitempty"`
}

// Shots — скриншоты.
type Shots struct {
	Folder string `json:"folder,omitempty"`
	Clean  Clean  `json:"clean"`
}

// Clean — автоочистка папки: файлы screenspy старше Days дней уходят в
// корзину (screenspy clean, раз в день по таймеру).
type Clean struct {
	Off  bool `json:"off,omitempty"`
	Days int  `json:"days"`
}

// Пределы и значение по умолчанию автоочистки.
const (
	DefaultCleanDays = 30
	MaxCleanDays     = 999
)

// Record — обычная запись экрана. Звук — у первого из записываемых
// мониторов.
type Record struct {
	Output  string `json:"output,omitempty"` // для записи из окна: пусто — с фокусом, AllOutputs — все
	Audio   bool   `json:"audio"`
	FPS     int    `json:"fps"`
	Bitrate int    `json:"bitrate"` // кбит/с
	Folder  string `json:"folder,omitempty"`
	Clean   Clean  `json:"clean"`
}

// Replay — мгновенный повтор. Какие мониторы пишутся — решает systemd
// (включённые службы), здесь только параметры.
type Replay struct {
	Seconds int    `json:"seconds"`
	FPS     int    `json:"fps"`
	Bitrate int    `json:"bitrate"` // кбит/с
	Sound   bool   `json:"sound"`   // звук — у первого из включённых мониторов (AudioOutput)
	Folder  string `json:"folder,omitempty"`
	Clean   Clean  `json:"clean"`
	// Remember — какие мониторы писались, когда повтор выключили целиком
	// (enabled off): enabled on включает их снова. Это память окна, а не
	// состояние: что пишется сейчас, знает только systemd.
	Remember []string `json:"remember,omitempty"`
}

// AllOutputs — выбор «все мониторы» у записи из окна (имени монитора
// «all» в sway не бывает: там HDMI-A-1, DP-2 и т. п.).
const AllOutputs = "all"

// Defaults — настройки по умолчанию: как было в скрипте повтора автора
// (60 с, 60 к/с, 10000 кбит/с).
func Defaults() Settings {
	c := Clean{Days: DefaultCleanDays}
	return Settings{
		Shots:  Shots{Clean: c},
		Record: Record{FPS: 60, Bitrate: 20000, Clean: c},
		Replay: Replay{Seconds: 60, FPS: 60, Bitrate: 10000, Clean: c},
	}
}

// Пределы значений: что принимает gpu-screen-recorder и что разумно.
const (
	MinSeconds, MaxSeconds = 5, 30 * 60
	MinFPS, MaxFPS         = 10, 240
	MinBitrate, MaxBitrate = 1000, 99000 // кбит/с: пять разрядов в окне, ~100 Мбит/с — с запасом
)

// fix — значения в пределах; ноль (поле не записано) — по умолчанию.
func (s *Settings) fix() {
	d := Defaults()
	fixInt(&s.Record.FPS, d.Record.FPS, MinFPS, MaxFPS)
	fixInt(&s.Record.Bitrate, d.Record.Bitrate, MinBitrate, MaxBitrate)
	fixInt(&s.Replay.Seconds, d.Replay.Seconds, MinSeconds, MaxSeconds)
	fixInt(&s.Replay.FPS, d.Replay.FPS, MinFPS, MaxFPS)
	fixInt(&s.Replay.Bitrate, d.Replay.Bitrate, MinBitrate, MaxBitrate)
	for _, c := range []*Clean{&s.Shots.Clean, &s.Record.Clean, &s.Replay.Clean} {
		fixInt(&c.Days, DefaultCleanDays, 1, MaxCleanDays)
	}
	for a, k := range s.Keys {
		if !a.Valid() || strings.TrimSpace(k) == "" {
			delete(s.Keys, a)
		}
	}
}

func fixInt(v *int, def, lo, hi int) {
	switch {
	case *v == 0:
		*v = def
	case *v < lo:
		*v = lo
	case *v > hi:
		*v = hi
	}
}

// ConfPath — путь к файлу настроек.
func ConfPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ConfDir, ConfFile), nil
}

// Load — настройки из файла; файла нет — по умолчанию.
func Load() (Settings, error) {
	path, err := ConfPath()
	if err != nil {
		return Defaults(), err
	}
	return load(path)
}

func load(path string) (Settings, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return Defaults(), nil
	}
	if err != nil {
		return Defaults(), err
	}
	var s Settings
	if err := json.Unmarshal(b, &s); err != nil {
		return Defaults(), err
	}
	s.fix()
	return s, nil
}

// Save — записать настройки целиком или не записать вовсе.
func Save(s Settings) error {
	path, err := ConfPath()
	if err != nil {
		return err
	}
	return save(path, s)
}

func save(path string, s Settings) error {
	s.fix()
	b, err := json.MarshalIndent(s, "", "\t")
	if err != nil {
		return err
	}
	return WriteFile(path, append(b, '\n'))
}

// WriteFile пишет файл через временный рядом и переименование (как
// intrusive и layouttool): файл всегда либо старый, либо новый целиком.
func WriteFile(path string, data []byte) error {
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

// Папки по умолчанию — внутри папок пользователя XDG, как было у автора:
// ~/Pictures/Screenshots, ~/Videos/Recordings, ~/Videos/InstantReplays.
const (
	shotsSub  = "Screenshots"
	recordSub = "Recordings"
	replaySub = "InstantReplays"
)

// ShotsDir, RecordDir, ReplayDir — папки скриншотов, записей и повторов
// (у повтора внутри — по папке на монитор).
func (s Settings) ShotsDir() string  { return folder(s.Shots.Folder, "PICTURES", shotsSub) }
func (s Settings) RecordDir() string { return folder(s.Record.Folder, "VIDEOS", recordSub) }
func (s Settings) ReplayDir() string { return folder(s.Replay.Folder, "VIDEOS", replaySub) }

// folder — своя папка (~ — домашний каталог) или папка XDG + sub.
func folder(own, xdg, sub string) string {
	home, _ := os.UserHomeDir()
	if own != "" {
		if rest, ok := strings.CutPrefix(own, "~"); ok && (rest == "" || rest[0] == '/') {
			return home + rest
		}
		return own
	}
	return filepath.Join(userDir(xdg, home), sub)
}

// userDir — папка пользователя XDG (xdg-user-dir PICTURES); нет утилиты —
// ~/Pictures или ~/Videos.
func userDir(name, home string) string {
	if out, err := exec.Command("xdg-user-dir", name).Output(); err == nil {
		if d := strings.TrimSpace(string(out)); filepath.IsAbs(d) && d != home {
			return d
		}
	}
	return filepath.Join(home, strings.ToUpper(name[:1])+strings.ToLower(name[1:]))
}

// Short — путь для подписи: домашний каталог как ~.
func Short(path string) string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return path
	}
	if rest, ok := strings.CutPrefix(path, home); ok && (rest == "" || rest[0] == '/') {
		return "~" + rest
	}
	return path
}
