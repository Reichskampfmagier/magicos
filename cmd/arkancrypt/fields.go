package main

import (
	"errors"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"

	"magicos/internal/polkit"
	"magicos/internal/theme"
)

// Поля секретов: пароль архива (secretField) и пароль системы (authField).
// Набранное живёт в []rune и []byte и затирается: строку (string) из памяти
// не стереть. Вставленное из буфера обмена приходит строкой — тут остаётся
// копия, но она и так лежит в буфере.

// PassLimit — самый длинный пароль, в знаках. Длиннее — отказ, а не обрезка:
// обрезанный молча пароль не подошёл бы нигде, кроме arkancrypt.
const PassLimit = 256

// WeakPass — новый пароль короче — окно предупреждает (но не запрещает).
const WeakPass = 12

const (
	errTooLong = plain("too long · 256 characters at most")
	errLines   = plain("can't paste more than one line")
)

// secretField — поле пароля. Знаки — в []rune с запасом ёмкости, чтобы
// ввод не переносил их в новую память; после использования затираются.
type secretField struct{ text []rune }

func newSecret() secretField { return secretField{make([]rune, 0, PassLimit+64)} }

func (f *secretField) wipe() {
	clear(f.text[:cap(f.text)])
	f.text = f.text[:0]
}

// bytes — пароль в UTF-8, сразу в []byte.
func (f *secretField) bytes() []byte {
	b := make([]byte, 0, len(f.text)*utf8.UTFMax)
	for _, r := range f.text {
		b = utf8.AppendRune(b, r)
	}
	return b
}

// isKey — в поле набрано похожее на ключ восстановления.
func (f *secretField) isKey() bool {
	b := f.bytes()
	defer clear(b)
	return looksLikeKey(b)
}

// edit — клавиша в поле; ok — она к нему относится.
func (f *secretField) edit(msg tea.KeyPressMsg) (ok bool, err error) {
	typed := msg.Mod&(tea.ModCtrl|tea.ModAlt) == 0
	if typed && len(f.text)+utf8.RuneCountInString(msg.Text) > PassLimit && msg.Text != "" {
		return true, errTooLong
	}
	text, ok := theme.EditText(msg, f.text, PassLimit)
	if ok {
		f.text = text
	}
	return ok, nil
}

// paste — вставка из буфера обмена. Перевод строки в конце — от
// скопированной строки, в пароль не входит.
func (f *secretField) paste(s string) error {
	s = strings.TrimRight(s, "\r\n")
	if strings.ContainsFunc(s, unicode.IsControl) {
		return errLines
	}
	if len(f.text)+utf8.RuneCountInString(s) > PassLimit {
		return errTooLong
	}
	for _, r := range s {
		f.text = append(f.text, r)
	}
	return nil
}

func equalRunes(a, b []rune) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

type (
	authRequestMsg struct{ req polkit.Request }
	authResultMsg  struct {
		req polkit.Request
		err error
	}
	authGoneMsg struct{ req polkit.Request } // запрос кончился: принят, отменён или polkitd передумал
)

// waitAuth ждёт следующего запроса пароля системы.
func waitAuth(a *polkit.Agent) tea.Cmd {
	if a == nil {
		return nil
	}
	return func() tea.Msg { return authRequestMsg{a.Next()} }
}

// withAgent — сделать do, отвечая polkit паролем системы из окна. Агент не
// зарегистрировался (нет polkitd) — всё равно сделать: своё закрывается и
// без пароля, а где пароль нужен, откажет сам udisks2.
func withAgent(a *polkit.Agent, do func() error) error {
	if a == nil {
		return do()
	}
	ran := false
	err := a.With(func() error { ran = true; return do() })
	if !ran {
		return do()
	}
	return err
}

// authField — поле пароля системы: он нужен polkit, чтобы подключить файл
// как диск и дать права на новую файловую систему.
type authField struct {
	req      polkit.Request
	text     secretField
	picked   time.Time
	checking bool
	err      string
}

func newAuth(req polkit.Request) *authField {
	return &authField{req: req, text: newSecret(), picked: time.Now()}
}

// of — поле a — для запроса req (nil — поля нет).
func (a *authField) of(req polkit.Request) bool { return a != nil && a.req.Done == req.Done }

// watch ждёт конца запроса: поле на экране живёт столько же.
func (a *authField) watch() tea.Cmd {
	req := a.req
	return func() tea.Msg { <-req.Done; return authGoneMsg{req} }
}

// refuse — пароля не будет: udisks2 ответит «canceled».
func (a *authField) refuse() {
	a.text.wipe()
	go a.req.Cancel()
}

// key — клавиша в поле: буквы — в поле, Enter — проверить.
func (a *authField) key(msg tea.KeyPressMsg, k string) tea.Cmd {
	if a.checking {
		return nil
	}
	if k == "enter" {
		if len(a.text.text) == 0 {
			return nil
		}
		pass := a.text.bytes()
		a.text.wipe()
		a.checking, a.err = true, ""
		req := a.req
		return func() tea.Msg { return authResultMsg{req, req.Answer(pass)} }
	}
	if ok, err := a.text.edit(msg); ok {
		a.say(err)
	}
	return nil
}

func (a *authField) paste(s string) {
	if !a.checking {
		a.say(a.text.paste(s))
	}
}

func (a *authField) say(err error) {
	a.err = ""
	if err != nil {
		a.err = err.Error()
	}
}

// result — итог проверки пароля. Принят — поле уберёт authGoneMsg.
func (a *authField) result(err error) {
	a.checking, a.picked = false, time.Now()
	switch {
	case err == nil, errors.Is(err, polkit.ErrCanceled):
	case errors.Is(err, polkit.ErrWrongPassword):
		a.err = "wrong password"
	default:
		a.err = theme.Safe(firstLine(err.Error()))
	}
}

// line — строка поля шириной w (0 — без предела): длинный пароль —
// последние точки, ошибка — справа.
func (a *authField) line(st theme.Styles, now time.Time, w int) string {
	label := "system password for " + theme.Safe(a.req.User)
	if a.err != "" {
		label = "system password" // место — ошибке
	}
	l := "  " + fg(st.Gray[1], label+"  ")
	tail := ""
	switch {
	case a.checking:
		tail = fg(st.Gray[1], "  checking…")
	case a.err != "":
		tail = fg(st.Color(theme.Error), "  "+theme.GlyphError+" "+a.err)
	}
	return l + dots(st, len(a.text.text), room(w, l, tail)) + fg(st.Blink(now, a.picked), theme.GlyphCaret) + tail
}

// room — сколько точек пароля влезет в ширину w между началом l и хвостом.
func room(w int, l, tail string) int {
	if w <= 0 {
		return PassLimit
	}
	return max(w-width(l)-width(tail)-1, 1)
}

// dots — вместо знаков пароля — точки, не больше max.
func dots(st theme.Styles, n, max int) string {
	return fg(st.Gray[3], strings.Repeat("•", min(n, max)))
}
