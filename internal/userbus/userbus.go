// Package userbus — подключение к шине пользователя, которую держит
// systemd ($XDG_RUNTIME_DIR/bus): на ней живут systemd пользователя и
// службы MagicOS. Обычно это и есть сессионная шина. Но если графическую
// сессию запустили через dbus-run-session, у неё своя отдельная шина, где
// ни systemd пользователя, ни служб нет, — поэтому шина systemd берётся
// напрямую, когда она есть.
package userbus

import (
	"os"
	"path/filepath"

	"github.com/godbus/dbus/v5"
)

// Connect — подключение к шине пользователя.
func Connect() (*dbus.Conn, error) {
	if dir := os.Getenv("XDG_RUNTIME_DIR"); filepath.IsAbs(dir) {
		path := filepath.Join(dir, "bus")
		if fi, err := os.Stat(path); err == nil && fi.Mode().Type() == os.ModeSocket {
			return dbus.Connect("unix:path=" + path)
		}
	}
	return dbus.ConnectSessionBus()
}
