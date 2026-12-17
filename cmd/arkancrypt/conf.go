package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"time"
)

// Настройки arkancrypt — вне архива, как у других утилит: они нужны, пока
// архив закрыт. Пишет окно (меню S), читает служба watch.
const ConfFile = ".config/magicos/arkancrypt.json" // от домашней папки

// DefaultIdle — простой по умолчанию, минуты.
const DefaultIdle = 15

// MaxIdle — самый долгий простой: 23 ч 59 мин (ячейки часов и минут).
const MaxIdle = 23*60 + 59

// conf — содержимое ConfFile.
type conf struct {
	IdleOff bool `json:"idleOff,omitempty"`     // не закрывать после простоя
	IdleMin int  `json:"idleMinutes,omitempty"` // простой, минуты; 0 — DefaultIdle
}

func (p paths) Conf() string { return filepath.Join(p.Home, ConfFile) }

// idleOn — закрывать ли после простоя.
func (c conf) idleOn() bool { return !c.IdleOff }

// idleMinutes — простой, минуты (даже если выключен).
func (c conf) idleMinutes() int {
	if c.IdleMin <= 0 {
		return DefaultIdle
	}
	return min(c.IdleMin, MaxIdle)
}

// idle — простой как длительность; 0 — выключено.
func (c conf) idle() time.Duration {
	if !c.idleOn() {
		return 0
	}
	return time.Duration(c.idleMinutes()) * time.Minute
}

// loadConf — настройки; файла нет или он испорчен — по умолчанию.
func loadConf(p paths) conf {
	var c conf
	b, err := os.ReadFile(p.Conf())
	if err != nil {
		return c
	}
	if json.Unmarshal(b, &c) != nil {
		return conf{}
	}
	return c
}

// saveConf пишет настройки целиком или не пишет вовсе: через временный
// файл рядом и переименование (как intrusive).
func saveConf(p paths, c conf) error {
	b, err := json.MarshalIndent(c, "", "\t")
	if err != nil {
		return err
	}
	path := p.Conf()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(append(b, '\n')); err != nil {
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

// confStamp — когда настройки менялись в последний раз (служба перечитывает
// их, только если время другое).
func confStamp(p paths) time.Time {
	fi, err := os.Stat(p.Conf())
	if err != nil {
		return time.Time{}
	}
	return fi.ModTime()
}
