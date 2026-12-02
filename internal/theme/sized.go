package theme

import (
	"image/color"
	"strconv"
	"strings"

	"github.com/charmbracelet/x/ansi"
)

// Крупный текст настоящим шрифтом терминала — протокол размера текста kitty
// (OSC 66): текст в scale раз выше и шире обычного (kitty умеет до 7).
//
// Рисовалка Bubble Tea такие команды выбрасывает, поэтому крупный текст
// печатается в обход неё:
//  1. В кадре на его месте оставляется пустое место — Reserve.
//  2. Готовый кадр передаётся Locate: он находит, где оказались эти места,
//     и заменяет их пробелами.
//  3. Сразу после кадра утилита печатает текст на найденные места — Sized
//     (через tea.Raw).

// SizedWidth — ширина крупного текста в колонках.
func SizedWidth(text string, scale int) int { return ansi.StringWidth(text) * scale }

// Reserve — пустое место под крупный текст номер id (0–63): прямоугольник
// SizedWidth × scale строк, заполненный особым невидимым знаком.
func Reserve(id int, text string, scale int) string {
	row := strings.Repeat(string(reserveRune(id)), SizedWidth(text, scale))
	return strings.TrimSuffix(strings.Repeat(row+"\n", scale), "\n")
}

// Spot — где на экране оказалось место под крупный текст (с нуля).
type Spot struct{ Col, Row int }

// Locate находит в готовом кадре места, оставленные Reserve, и заменяет
// их пробелами. Возвращает кадр и левый верхний угол каждого места.
func Locate(frame string) (string, map[int]Spot) {
	spots := map[int]Spot{}
	for row, line := range strings.Split(ansi.Strip(frame), "\n") {
		col := 0
		for _, r := range line {
			if id, ok := reserveID(r); ok {
				if _, seen := spots[id]; !seen {
					spots[id] = Spot{col, row}
				}
			}
			col += ansi.StringWidth(string(r))
		}
	}
	return strings.Map(func(r rune) rune {
		if _, ok := reserveID(r); ok {
			return ' '
		}
		return r
	}, frame), spots
}

// Sized — команда терминалу: напечатать text размером scale цветом c
// в месте at, bold — жирным. Курсор и цвет потом возвращаются как были.
func Sized(at Spot, scale int, text string, c color.Color, bold bool) string {
	return SizedOn(at, scale, text, c, nil, bold)
}

// SizedOn — то же, что Sized, но на фоне bg (nil — без фона): крупная
// кнопка или отмеченный день. Фон ложится на весь крупный текст.
func SizedOn(at Spot, scale int, text string, c, bg color.Color, bold bool) string {
	style := ansi.Style{}.ForegroundColor(c)
	if bg != nil {
		style = style.BackgroundColor(bg)
	}
	if bold {
		style = style.Bold()
	}
	return ansi.SaveCursor +
		ansi.CursorPosition(at.Col+1, at.Row+1) +
		style.String() +
		"\x1b]66;s=" + strconv.Itoa(scale) + ";" + text + "\a" +
		ansi.ResetStyle +
		ansi.RestoreCursor
}

// Знаки из области Unicode для частного использования: в обычном тексте
// не встречаются.
const reserveBase = 0xF0A00

func reserveRune(id int) rune { return rune(reserveBase + id) }

func reserveID(r rune) (int, bool) {
	if r >= reserveBase && r < reserveBase+64 {
		return int(r - reserveBase), true
	}
	return 0, false
}

// Дробный размер (ключи n и d протокола): шрифт в scale·num/den раз больше
// обычного, в блоке высотой scale строк, по вертикали по центру. Текст
// режется на куски, у каждого ширина блока (w) ровно равна ширине текста
// таким шрифтом — так буквы идут без лишних промежутков. Например, scale 2,
// num/den 5/8 — шрифт в 1,25 раза больше, куски по 8 знаков шириной 10.

// fracChunk — сколько знаков в куске и ширина его блока в знаках.
func fracChunk(num, den int) (chars, w int) {
	a, b := num, den
	for b != 0 {
		a, b = b, a%b
	}
	chars = den / a
	return chars, chars * num / den
}

// fracPad — текст, дополненный пробелами поровну с краёв до целых кусков.
func fracPad(text string, num, den int) []rune {
	chars, _ := fracChunk(num, den)
	r := []rune(text)
	pad := (chars - len(r)%chars) % chars
	out := []rune(strings.Repeat(" ", pad/2) + text + strings.Repeat(" ", pad-pad/2))
	return out
}

// SizedFracWidth — ширина текста дробного размера в колонках.
func SizedFracWidth(text string, scale, num, den int) int {
	chars, w := fracChunk(num, den)
	return len(fracPad(text, num, den)) / chars * w * scale
}

// SizedFracOn — то же, что SizedOn, но дробного размера scale·num/den.
// Место под него — ReserveBox(SizedFracWidth, scale).
func SizedFracOn(at Spot, scale, num, den int, text string, c, bg color.Color, bold bool) string {
	style := ansi.Style{}.ForegroundColor(c)
	if bg != nil {
		style = style.BackgroundColor(bg)
	}
	if bold {
		style = style.Bold()
	}
	chars, w := fracChunk(num, den)
	keys := "s=" + strconv.Itoa(scale) + ":w=" + strconv.Itoa(w) +
		":n=" + strconv.Itoa(num) + ":d=" + strconv.Itoa(den) + ":v=2"
	var b strings.Builder
	b.WriteString(ansi.SaveCursor + ansi.CursorPosition(at.Col+1, at.Row+1) + style.String())
	r := fracPad(text, num, den)
	for i := 0; i < len(r); i += chars {
		b.WriteString("\x1b]66;" + keys + ";" + string(r[i:i+chars]) + "\a")
	}
	b.WriteString(ansi.ResetStyle + ansi.RestoreCursor)
	return b.String()
}
