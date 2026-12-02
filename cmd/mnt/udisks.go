package main

import (
	"errors"
	"fmt"
	"strings"

	"github.com/godbus/dbus/v5"

	"magicos/internal/theme"
)

// Монтирование — через udisks2 по D-Bus. Права проверяет polkit:
// для флешек в локальной сессии пароль обычно не нужен, а если нужен —
// его спросит polkit в момент действия. Своего кода с root нет.

const (
	udisksDest    = "org.freedesktop.UDisks2"
	udisksManager = "/org/freedesktop/UDisks2/Manager"
	udisksErr     = "org.freedesktop.UDisks2.Error."
)

type noOpts = map[string]dbus.Variant

// resolve находит объект udisks2 для устройства (/dev/...).
func resolve(conn *dbus.Conn, devPath string) (dbus.BusObject, error) {
	var paths []dbus.ObjectPath
	err := conn.Object(udisksDest, udisksManager).Call(
		"org.freedesktop.UDisks2.Manager.ResolveDevice", 0,
		map[string]dbus.Variant{"path": dbus.MakeVariant(devPath)}, noOpts{},
	).Store(&paths)
	if err != nil {
		return nil, err
	}
	if len(paths) == 0 {
		return nil, fmt.Errorf("device not found")
	}
	return conn.Object(udisksDest, paths[0]), nil
}

// withFilesystem находит объект udisks2 для устройства и вызывает на нём fn.
func withFilesystem(devPath string, fn func(dbus.BusObject) error) error {
	conn, err := dbus.ConnectSystemBus()
	if err != nil {
		return err
	}
	defer conn.Close()
	o, err := resolve(conn, devPath)
	if err != nil {
		return err
	}
	return fn(o)
}

// mount монтирует устройство и возвращает, куда.
func mount(devPath string) (string, error) {
	var where string
	err := withFilesystem(devPath, func(o dbus.BusObject) error {
		return o.Call("org.freedesktop.UDisks2.Filesystem.Mount", 0, noOpts{}).Store(&where)
	})
	return where, err
}

// unmount отмонтирует устройство.
func unmount(devPath string) error {
	return withFilesystem(devPath, func(o dbus.BusObject) error {
		return o.Call("org.freedesktop.UDisks2.Filesystem.Unmount", 0, noOpts{}).Err
	})
}

// eject безопасно извлекает диск целиком и отключает питание. Интерфейс
// предлагает это только для несмонтированной флешки; отмонтирование здесь —
// страховка, если что-то успели смонтировать в обход mnt. После этого флешку
// можно вынуть. Если отключить питание нельзя — просит диск извлечь
// носитель (так бывает у кардридеров).
func eject(disk device) error {
	conn, err := dbus.ConnectSystemBus()
	if err != nil {
		return err
	}
	defer conn.Close()

	var unmountAll func(d device) error
	unmountAll = func(d device) error {
		for _, c := range d.Children {
			if err := unmountAll(c); err != nil {
				return err
			}
		}
		if !d.mounted() {
			return nil
		}
		o, err := resolve(conn, d.Path)
		if err != nil {
			return err
		}
		return o.Call("org.freedesktop.UDisks2.Filesystem.Unmount", 0, noOpts{}).Err
	}
	if err := unmountAll(disk); err != nil {
		return err
	}

	block, err := resolve(conn, disk.Path)
	if err != nil {
		return err
	}
	v, err := block.GetProperty("org.freedesktop.UDisks2.Block.Drive")
	if err != nil {
		return err
	}
	drivePath, ok := v.Value().(dbus.ObjectPath)
	if !ok || drivePath == "/" {
		return fmt.Errorf("no drive")
	}
	drive := conn.Object(udisksDest, drivePath)

	if v, err := drive.GetProperty("org.freedesktop.UDisks2.Drive.CanPowerOff"); err == nil {
		if can, _ := v.Value().(bool); can {
			return drive.Call("org.freedesktop.UDisks2.Drive.PowerOff", 0, noOpts{}).Err
		}
	}
	return drive.Call("org.freedesktop.UDisks2.Drive.Eject", 0, noOpts{}).Err
}

// describe переводит ошибку в состояние строки и короткую подпись.
func describe(err error) (theme.State, string) {
	var de dbus.Error
	if errors.As(err, &de) {
		switch strings.TrimPrefix(de.Name, udisksErr) {
		case "DeviceBusy":
			return theme.Busy, "busy · in use"
		case "NotAuthorized", "NotAuthorizedCanObtain", "NotAuthorizedDismissed":
			return theme.Error, "not allowed"
		case "AlreadyMounted":
			return theme.Error, "already mounted"
		case "NotMounted":
			return theme.Error, "not mounted"
		}
	}
	msg := err.Error()
	if i := strings.IndexByte(msg, '\n'); i >= 0 {
		msg = msg[:i]
	}
	return theme.Error, "failed · " + msg
}
