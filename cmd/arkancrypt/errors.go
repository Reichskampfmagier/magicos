package main

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/godbus/dbus/v5"
	"golang.org/x/sys/unix"

	"magicos/internal/polkit"
	"magicos/internal/theme"
)

// Ошибки словом. Своя ошибка (plain) — уже готовая подпись, показывается как
// есть; чужая (udisks2, cryptsetup, tar, ядро) — с «failed · » впереди.

// plain — своя ошибка arkancrypt.
type plain string

func (e plain) Error() string { return string(e) }

func plainf(format string, args ...any) error { return plain(fmt.Sprintf(format, args...)) }

// detail — своя ошибка kind с подробностями: показывается text, а errors.Is
// узнаёт kind.
type detail struct {
	kind plain
	text string
}

func (e detail) Error() string { return e.text }
func (e detail) Unwrap() error { return e.kind }

const (
	errCanceled   = plain("canceled")
	errExists     = plain("archive already exists") // create и restore никогда не перезаписывают
	errLocked     = plain("another arkancrypt is busy")
	errWrongPass  = plain("wrong password")
	errNoArchive  = plain("no archive")
	errOtherUser  = plain("used by another user")
	errBusy       = plain("files in use")
	errHeldOthers = plain("held by another user or root") // держателя не видно
	errNested     = plain("something is mounted inside")  // или образ диска из архива подключён
	errKeyInRAM   = plain("unmounted, but the key is still in memory · close again")
	errStillOpen  = plain("still open · close again")
	errDepotTaken = plain("~/Depot exists · not linked")
	errGone       = plain("archive file was deleted · closing would lose the data")
)

// lowSpace — на диске меньше места, чем нужно (need).
func lowSpace(need uint64) error {
	return plainf("low space · need %s free", strings.TrimSpace(humanSize(need)))
}

// explain — ошибка для человека: коротко и без имён D-Bus.
func explain(err error) string {
	var own plain
	var more detail
	var de dbus.Error
	switch {
	case isCanceled(err):
		return string(errCanceled)
	case errors.As(err, &more):
		return more.text
	case errors.As(err, &own):
		return string(own)
	case errors.Is(err, context.DeadlineExceeded):
		return "udisks2 does not answer"
	case errors.Is(err, unix.ENOSPC):
		return "no space left on the disk"
	case errors.As(err, &de):
		switch strings.TrimPrefix(de.Name, udisksErr) {
		case "NotAuthorized", "NotAuthorizedCanObtain":
			return "not allowed"
		case "DeviceBusy":
			return "device is busy"
		case "org.freedesktop.DBus.Error.ServiceUnknown", "org.freedesktop.DBus.Error.NameHasNoOwner",
			"org.freedesktop.DBus.Error.Spawn.ServiceNotFound":
			return "udisks2 is not running"
		case "org.freedesktop.DBus.Error.NoReply", "org.freedesktop.DBus.Error.Timeout":
			return "udisks2 does not answer"
		}
	}
	return "failed · " + theme.Safe(firstLine(err.Error()))
}

// isCanceled — человек сам отказался: Esc, отказ на вопрос о пароле системы.
func isCanceled(err error) bool {
	return errors.Is(err, errCanceled) || errors.Is(err, context.Canceled) || errors.Is(err, polkit.ErrCanceled) ||
		isDBus(err, udisksErr+"NotAuthorizedDismissed", udisksErr+"Cancelled")
}

// errState — цвет ошибки: отказ самого человека — не ошибка (серый), занятый
// архив — фиолетовый, остальное — коралловый.
func errState(err error) theme.State {
	switch {
	case isCanceled(err):
		return theme.Inactive
	case errors.Is(err, errBusy):
		return theme.Busy
	}
	return theme.Error
}

func isDBus(err error, names ...string) bool {
	var de dbus.Error
	if !errors.As(err, &de) {
		return false
	}
	for _, n := range names {
		if de.Name == n {
			return true
		}
	}
	return false
}

// isBusy — устройство или файловую систему кто-то держит. udisks2 говорит
// это и именем ошибки, и только текстом внутри Failed.
func isBusy(err error) bool {
	return errors.Is(err, errBusy) || isDBus(err, udisksErr+"DeviceBusy") ||
		(isDBus(err, udisksErr+"Failed") && strings.Contains(err.Error(), "busy"))
}

// notThere — у udisks2 (ещё или уже) нет такого устройства или его части.
func notThere(err error) bool {
	const p = "org.freedesktop.DBus.Error."
	return isDBus(err, p+"UnknownObject", p+"UnknownMethod", p+"UnknownInterface", p+"NoSuchObject")
}

func firstLine(s string) string {
	s, _, _ = strings.Cut(s, "\n")
	return s
}
