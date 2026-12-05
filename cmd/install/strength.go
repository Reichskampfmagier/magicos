package main

import (
	"math"
	"strings"
	"unicode"
)

// Сложность пароля — грубая оценка, сколько вариантов нужно перебрать,
// в битах: длина × log2(сколько разных знаков могло стоять на месте).
//
//   - Набор знаков — по тому, какие виды знаков есть в пароле: строчные
//     латинские (26), заглавные (26), цифры (10), прочие знаки ASCII (33),
//     всё остальное, например кириллица (66).
//   - Повтор знака (aa) и шаг по порядку (abc, 123, cba) почти ничего не
//     добавляют: такой знак считается за половину.
//   - Имя пользователя внутри пароля не считается совсем.
//   - Пароли из списка самых частых — ноль: их перебирают первыми.
//
// Замок справа — 5 дисков: зелёных столько, сколько ступеней пройдено
// (strengthSteps), остальные красные.

// strengthSteps — сколько бит нужно для каждого зелёного диска.
var strengthSteps = [5]float64{16, 28, 40, 52, 64}

// common — самые частые пароли (в нижнем регистре).
var common = map[string]bool{
	"password": true, "passw0rd": true, "123456": true, "12345678": true, "123456789": true,
	"qwerty": true, "qwerty123": true, "111111": true, "letmein": true, "admin": true,
	"iloveyou": true, "welcome": true, "monkey": true, "dragon": true, "abc123": true,
	"football": true, "sunshine": true, "princess": true, "magicos": true, "linux": true,
	"archlinux": true, "root": true, "toor": true, "changeme": true,
}

// strengthBits — оценка сложности пароля pass в битах; name — имя
// пользователя.
func strengthBits(pass []rune, name string) float64 {
	if len(pass) == 0 || common[strings.ToLower(string(pass))] {
		return 0
	}
	// Имя внутри пароля — выкинуть (без учёта регистра).
	if n := []rune(name); len(n) >= 3 {
		low := []rune(strings.ToLower(string(pass)))
		if i := strings.Index(string(low), strings.ToLower(name)); i >= 0 {
			at := len([]rune(string(low)[:i]))
			pass = append(append([]rune(nil), pass[:at]...), pass[at+len(n):]...)
		}
	}
	var lower, upper, digit, symbol, other bool
	length := 0.0
	for i, r := range pass {
		switch {
		case r >= 'a' && r <= 'z':
			lower = true
		case r >= 'A' && r <= 'Z':
			upper = true
		case r >= '0' && r <= '9':
			digit = true
		case r < 128 && unicode.IsPrint(r):
			symbol = true
		default:
			other = true
		}
		if i > 0 && math.Abs(float64(r-pass[i-1])) <= 1 { // повтор или шаг по порядку
			length += 0.5
		} else {
			length++
		}
	}
	pool := 0
	for _, k := range []struct {
		on bool
		n  int
	}{{lower, 26}, {upper, 26}, {digit, 10}, {symbol, 33}, {other, 66}} {
		if k.on {
			pool += k.n
		}
	}
	if pool < 2 {
		return 0
	}
	return length * math.Log2(float64(pool))
}

// dialsGreen — сколько дисков замка зелёные при сложности bits.
func dialsGreen(bits float64) int {
	n := 0
	for _, s := range strengthSteps {
		if bits >= s {
			n++
		}
	}
	return n
}

// strengthWords — сложность словом по числу зелёных дисков.
var strengthWords = [6]string{"very weak", "weak", "fair", "good", "strong", "very strong"}

// strengthAdvice — что сделать, чтобы пароль стал сложнее; "" — и так
// хорошо.
func strengthAdvice(pass []rune, green int) string {
	if green == len(strengthSteps) {
		return ""
	}
	var upper, digit, symbol bool
	for _, r := range pass {
		switch {
		case r >= 'A' && r <= 'Z':
			upper = true
		case r >= '0' && r <= '9':
			digit = true
		case r >= 'a' && r <= 'z':
		default:
			symbol = true
		}
	}
	switch {
	case len(pass) < 8:
		return "make it longer"
	case !digit:
		return "add digits"
	case !symbol:
		return "add symbols"
	case !upper:
		return "add capitals"
	}
	return "make it longer"
}
