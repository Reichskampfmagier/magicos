package main

import (
	"errors"
	"fmt"
	"image/color"
	"os/exec"
	"strings"
	"time"

	"charm.land/lipgloss/v2"
	"github.com/godbus/dbus/v5"
	"rsc.io/qr"

	"magicos/internal/theme"
)

// Пароль и QR известной сети. Сохранённые пароли iwd лежат в /var/lib/iwd,
// их читает только root, поэтому их читает помощник wifi-pass, запущенный
// через pkexec по своему polkit-правилу: пароль системы спрашивается
// каждый раз (dist/polkit-1/actions/org.magicos.wifi.policy) — в поле под
// строкой, через нашего агента polkit (polkit.go). Пароль сети приходит
// через канал из вывода помощника, показывается под строкой и сам
// скрывается через RevealFor или по любой клавише; после этого затирается.

// helperPath — помощник (ставится пакетом, этап 7).
const helperPath = "/usr/lib/magicos/wifi-pass"

// RevealFor — сколько показывать пароль или QR.
const RevealFor = 30 * time.Second

// Коды выхода помощника (cmd/wifi-pass) и pkexec.
const (
	exitNotFound     = 2
	exitNoPassphrase = 3
	pkexecDismissed  = 126 // окно пароля закрыли
	pkexecDenied     = 127 // не разрешено или пароль неверный
)

var (
	errNoHelper     = errors.New("helper is not installed")
	errNoPassphrase = errors.New("no original password stored — only a derived key")
)

// revealKind — что показываем.
type revealKind int

const (
	showPassword revealKind = iota
	showQR
)

// secretView — показанный под строкой пароль или QR.
type secretView struct {
	path   dbus.ObjectPath
	kind   revealKind
	name   string
	hidden bool       // скрытая сеть — для QR
	open   bool       // открытая сеть: пароля нет
	pass   []byte     // пароль; затирается, когда скрываем
	qr     []string   // QR (в нём тоже пароль) — строится один раз
	err    string     // не вышло — почему
	auth   *authField // ждём пароль системы (polkit); nil — не ждём
	gen    int        // номер показа: таймер скрытия старого показа не трогает новый
}

// wipe затирает пароль и QR с ним.
func (v *secretView) wipe() {
	for i := range v.pass {
		v.pass[i] = 0
	}
	v.pass, v.qr = nil, nil
}

// ready — пароль пришёл: для QR строим картинку сразу.
func (v *secretView) ready(st theme.Styles) {
	if v.kind != showQR {
		return
	}
	q, err := qrLines(st, wifiQR(v.name, v.pass, v.open, v.hidden))
	if err != nil {
		v.err = "qr: " + err.Error()
		return
	}
	v.qr = q
}

// secretMsg — помощник закончил.
type secretMsg struct {
	gen  int
	pass []byte
	err  error
}

// hideMsg — пора скрыть показ gen.
type hideMsg struct{ gen int }

// helperErr — коротко, почему не вышло.
func helperErr(err error) error {
	var ee *exec.ExitError
	if err == nil || !errors.As(err, &ee) {
		return err
	}
	switch ee.ExitCode() {
	case pkexecDismissed:
		return errors.New("canceled")
	case pkexecDenied:
		return errors.New("not allowed")
	case exitNotFound:
		return errors.New("no saved password")
	case exitNoPassphrase:
		return errNoPassphrase
	}
	return fmt.Errorf("helper failed (exit %d)", ee.ExitCode())
}

// wifiQR — текст QR для подключения: WIFI:T:WPA;S:<имя>;P:<пароль>;;
// Знаки \ ; , : " экранируются обратной косой.
func wifiQR(name string, pass []byte, open, hidden bool) string {
	esc := strings.NewReplacer(`\`, `\\`, `;`, `\;`, `,`, `\,`, `:`, `\:`, `"`, `\"`)
	var b strings.Builder
	if open {
		b.WriteString("WIFI:T:nopass;S:" + esc.Replace(name) + ";")
	} else {
		b.WriteString("WIFI:T:WPA;S:" + esc.Replace(name) + ";P:" + esc.Replace(string(pass)) + ";")
	}
	if hidden {
		b.WriteString("H:true;")
	}
	b.WriteString(";")
	return b.String()
}

// qrQuiet — поле вокруг QR в модулях: сканеры ищут светлую рамку.
const qrQuiet = 2

// qrLines — QR полублоками: знак — два модуля один над другим (▀: верх —
// цветом знака, низ — цветом фона). Тёмные модули на светлом поле, как
// ждут сканеры, при любой теме: светлое — более яркий из фона и яркого
// серого.
func qrLines(st theme.Styles, text string) ([]string, error) {
	code, err := qr.Encode(text, qr.M)
	if err != nil {
		return nil, err
	}
	light, dark := st.Gray[3], st.Bg
	if luma(dark) > luma(light) {
		light, dark = dark, light
	}
	n := code.Size + 2*qrQuiet
	black := func(x, y int) bool { return code.Black(x-qrQuiet, y-qrQuiet) }
	col := func(b bool) color.Color {
		if b {
			return dark
		}
		return light
	}
	var out []string
	for y := 0; y < n; y += 2 {
		var b strings.Builder
		for x := 0; x < n; x++ {
			top, bottom := black(x, y), y+1 < n && black(x, y+1)
			if y+1 >= n {
				bottom = false // нижняя половина последней строки — поле
			}
			b.WriteString(lipgloss.NewStyle().Foreground(col(top)).Background(col(bottom)).Render("▀"))
		}
		out = append(out, b.String())
	}
	return out, nil
}

func luma(c color.Color) float64 {
	r, g, b, _ := c.RGBA()
	return 0.2126*float64(r) + 0.7152*float64(g) + 0.0722*float64(b)
}

// authField — поле пароля системы под строкой сети: его просит polkit,
// чтобы показать пароль сети.
type authField struct {
	req      authRequest
	text     []rune
	picked   time.Time
	checking bool   // пароль отправили — ждём ответ
	err      string // прошлая попытка не удалась
}

// wipe затирает введённое.
func (a *authField) wipe() {
	for i := range a.text {
		a.text[i] = 0
	}
	a.text = a.text[:0]
}

// authLine — поле пароля системы под строкой шириной w.
func authLine(st theme.Styles, a *authField, w int, now time.Time) string {
	segs := []seg{{t: "     "}, {t: "password for " + a.req.User + "  ", c: st.Gray[1]},
		{t: strings.Repeat("•", len(a.text)), c: st.Gray[3]}, {t: theme.GlyphCaret, c: st.Blink(now, a.picked)}}
	switch {
	case a.checking:
		segs = append(segs, seg{t: "  checking…", c: st.Gray[1]})
	case a.err != "":
		segs = append(segs, seg{t: "  " + theme.GlyphError + " " + a.err, c: st.Color(theme.Error)})
	}
	return line(st, segs, w, false, nil)
}

// secretLines — строки показа под строкой сети шириной w.
func secretLines(st theme.Styles, v *secretView, w int, now time.Time) []string {
	text := func(segs ...seg) []string {
		return []string{line(st, append([]seg{{t: "     "}}, segs...), w, false, nil)}
	}
	switch {
	case v == nil:
		return nil
	case v.auth != nil:
		return []string{authLine(st, v.auth, w, now)}
	case v.err == errNoPassphrase.Error():
		return text(seg{t: v.err, c: st.Gray[1]}) // не ошибка — так хранит iwd
	case v.err != "":
		return text(seg{t: theme.GlyphError + " " + v.err, c: st.Color(theme.Error)})
	case v.pass == nil && !v.open:
		return text(seg{t: "authenticating…", c: st.Gray[1]})
	case v.kind == showPassword:
		return text(seg{t: "password  ", c: st.Gray[1]}, seg{t: string(v.pass), c: st.Gray[3]},
			seg{t: "   any key hides", c: st.Gray[0]})
	}
	out := make([]string, 0, len(v.qr)+1)
	for _, l := range v.qr {
		out = append(out, "     "+l)
	}
	return append(out, text(seg{t: "scan to join " + v.name + " · any key hides", c: st.Gray[0]})...)
}
