package main

import (
	_ "embed"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Изоляция встроенного Neovim (план, «Архив и безопасность»): свой
// init.lua вместо конфига пользователя, swap, shada и история правок
// выключены, всё, что Neovim всё же пишет, — в .lagezentrum/nvim базы, и
// запись файлов только внутри базы (init.lua). Рабочая папка Neovim — вне
// архива (workDir), чтобы он не держал архив занятым.

//go:embed init.lua
var initLua string

// AutosaveDelay — пауза в наборе, после которой текст сохраняется (init.lua).
const AutosaveDelay = time.Second

// NvimDir — служебная папка Neovim в базе.
const NvimDir = MarkerDir + "/nvim"

// nvimDirs — папки Neovim в базе, по переменным XDG_*. Лог Neovim — в
// state.
var nvimDirs = map[string]string{
	"XDG_CONFIG_HOME": "config",
	"XDG_DATA_HOME":   "data",
	"XDG_STATE_HOME":  "state",
	"XDG_CACHE_HOME":  "cache",
}

// Временная папка Neovim — не в базе: Neovim держит её открытой всё
// время работы (проверено), и архив был бы занят. Она — в служебной
// папке Lagezentrum в $XDG_RUNTIME_DIR (workDir): это память (tmpfs), а
// не диск, она закрыта для других и пропадает с концом сеанса.

// nvimEnv — окружение Neovim для базы base: как у Lagezentrum, но всё,
// куда Neovim пишет, — в .lagezentrum/nvim, временные файлы — в tmp
// рабочей папки work. Папки создаются (0700). Переменные, через которые
// Neovim взял бы чужие настройки, убраны.
func nvimEnv(base, work string) ([]string, error) {
	drop := map[string]bool{"TMPDIR": true, "NVIM_LOG_FILE": true, "VIMINIT": true, "MYVIMRC": true, "NVIM_APPNAME": true, "NVIM": true}
	for k := range nvimDirs {
		drop[k] = true
	}
	var env []string
	for _, kv := range os.Environ() {
		if k, _, _ := strings.Cut(kv, "="); !drop[k] {
			env = append(env, kv)
		}
	}
	dirs := []string{filepath.Join(work, "tmp"), filepath.Join(base, NvimDir, "backup")}
	for k, d := range nvimDirs {
		dirs = append(dirs, filepath.Join(base, NvimDir, d))
		env = append(env, k+"="+filepath.Join(base, NvimDir, d))
	}
	for _, d := range dirs {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return nil, err
		}
	}
	return append(env, "TMPDIR="+filepath.Join(work, "tmp")), nil
}

// realBase — папка базы без ссылок, с «/» в конце: с ней init.lua
// сравнивает пути записи.
func realBase(base string) (string, error) {
	p, err := filepath.EvalSymlinks(base)
	if err != nil {
		return "", err
	}
	return strings.TrimSuffix(p, "/") + "/", nil
}
