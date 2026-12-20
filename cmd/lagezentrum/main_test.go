package main

import (
	"os"
	"testing"
)

// TestMain — все тесты пакета с пустым HOME и XDG_RUNTIME_DIR во
// временной папке: настройки, база в «архиве» и рабочая папка Neovim не
// попадают в настоящие ~/.config/magicos и $XDG_RUNTIME_DIR.
func TestMain(m *testing.M) {
	tmp, err := os.MkdirTemp("", "lagezentrum-test-")
	if err != nil {
		panic(err)
	}
	os.Setenv("HOME", tmp+"/home")
	os.Setenv("XDG_RUNTIME_DIR", tmp+"/run")
	os.Unsetenv(BaseEnv)
	code := m.Run()
	os.RemoveAll(tmp)
	os.Exit(code)
}
