package main

import (
	"time"

	"magicos/internal/power"
)

// demoSleep — отсчёт автосна понарошку: 30 секунд от start, по кругу (как
// будто компьютер уснул и проснулся).
func demoSleep(start time.Time) func(time.Time) (power.AutosleepStatus, bool) {
	const after = 30 * time.Second
	return func(now time.Time) (power.AutosleepStatus, bool) {
		left := after - now.Sub(start)%after
		return power.AutosleepStatus{At: now.UnixMilli(), SleepAt: now.Add(left).UnixMilli(), After: after.Milliseconds()}, true
	}
}

// demo — greetd понарошку, для greeter --demo в обычном kitty: любой
// логин, пароль — demoPassword, сессия не запускается. Ведёт себя, как
// greetd: после логина просит пароль, неверный — auth_error.
type demo struct {
	user    string
	asked   bool // пароль спрошен
	started string
}

const demoPassword = "magic"

func (d *demo) send(r request) (response, error) {
	switch r.Type {
	case "create_session":
		d.user, d.asked = r.Username, true
		return response{Type: "auth_message", MessageType: "secret", Message: "Password: "}, nil
	case "post_auth_message_response":
		ok := d.asked && r.Response != nil && *r.Response == demoPassword
		d.asked = false
		if !ok {
			return response{Type: "error", ErrorType: "auth_error", Description: "pam_authenticate: AUTH_ERR"}, nil
		}
		return response{Type: "success"}, nil
	case "start_session":
		d.started = d.user
		return response{Type: "success"}, nil
	case "cancel_session":
		d.user, d.asked = "", false
		return response{Type: "success"}, nil
	}
	return response{Type: "error", ErrorType: "error", Description: "unknown request " + r.Type}, nil
}
