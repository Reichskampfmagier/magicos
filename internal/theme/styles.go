package theme

import (
	"image/color"
	"strings"

	"charm.land/lipgloss/v2"
)

// Styles — общие стили строчных утилит (меню прямо под командой).
type Styles struct {
	Palette

	Row      lipgloss.Style // обычная строка списка
	Selected lipgloss.Style // текст строки под курсором: ярче
	Cursor   lipgloss.Style // глиф курсора
	Dim      lipgloss.Style // тусклое: подписи, недоступные строки
	Header   lipgloss.Style // заголовок группы (например, диск над разделами)
	Hint     lipgloss.Style // подсказка клавиш внизу
	Error    lipgloss.Style // текст ошибки

	// SortKey — активная колонка/сортировка (ex): оранжевый текст.
	SortKey lipgloss.Style
	// List — роли списка файлов (minicommander).
	List ListStyles
}

// ListStyles — роли списка файлов. Признаки разнесены по разным
// средствам: курсор — инверсия, тип — цвет и жирность имени, выделение —
// глиф и подложка.
type ListStyles struct {
	Cursor     lipgloss.Style // строка под курсором: инверсия, SelFg на SelBg
	Selected   lipgloss.Style // подложка выделенной строки, на всю ширину
	SelectMark lipgloss.Style // глиф выделения (GlyphSelect)
	Dir        lipgloss.Style // «/» в конце имени папки: жирно
	DirName    lipgloss.Style // имя папки: синее (Folder)
	File       lipgloss.Style // обычный файл: на ступень тусклее папки — самый яркий серый
}

// New собирает стили, не зная точного цвета фона терминала.
func New() Styles { return ForBackground(nil) }

// ForBackground собирает стили под настоящий цвет фона терминала:
// тусклые подложки подмешиваются именно к нему.
func ForBackground(bg color.Color) Styles {
	p := NewPalette(bg)
	fg := func(i int) lipgloss.Style { return lipgloss.NewStyle().Foreground(p.Gray[i]) }
	return Styles{
		Palette:  p,
		Row:      fg(2),
		Selected: fg(3),
		Cursor:   fg(3),
		Dim:      fg(0),
		Header:   fg(1),
		Hint:     fg(0),
		Error:    lipgloss.NewStyle().Foreground(p.Error),
		SortKey:  lipgloss.NewStyle().Foreground(p.SortKey),
		List: ListStyles{
			Cursor:     lipgloss.NewStyle().Background(p.SelBg).Foreground(p.SelFg),
			Selected:   lipgloss.NewStyle().Background(p.ListSelBg),
			SelectMark: fg(3),
			Dir:        lipgloss.NewStyle().Bold(true),
			DirName:    lipgloss.NewStyle().Foreground(p.Folder),
			File:       fg(3),
		},
	}
}

// Glyph — глиф состояния, окрашенный в цвет состояния.
func (s Styles) Glyph(st State) string {
	return lipgloss.NewStyle().Foreground(s.Color(st)).Render(Glyph(st))
}

// Highlight — стиль строки под курсором: яркий текст на тусклом фоне
// цвета состояния (серый — просто выбрано, зелёный — смонтировано и т. д.).
func (s Styles) Highlight(st State) lipgloss.Style {
	return s.Selected.Background(s.Tint[st])
}

// GlyphOn — глиф состояния на фоне строки под курсором.
func (s Styles) GlyphOn(st State) string {
	return lipgloss.NewStyle().Foreground(s.Color(st)).Background(s.Tint[st]).Render(Glyph(st))
}

// Chip — короткая подпись у строки («mount?», «busy · nvim»): текст цвета
// состояния на тусклом фоне того же цвета, с полями по краям.
// Для серого — самый яркий серый.
func (s Styles) Chip(st State, q string) string {
	c := s.Color(st)
	if st == Inactive {
		c = s.Gray[3]
	}
	return lipgloss.NewStyle().Foreground(c).Background(s.Tint[st]).Render(" " + q + " ")
}

// Button — кнопка-индикатор состояния: ряд таких показывает, в каких
// состояниях может быть вещь и в каком она сейчас. У каждой кнопки фон
// своего состояния: у текущей (current) ButtonBgOn и текст цвета
// состояния, у остальных ButtonBg и серый текст.
func (s Styles) Button(st State, label string, current bool) string {
	return s.button(st, label, current, nil)
}

// TallButton — та же кнопка (Button) высотой rows строк: подпись — в
// средней строке, фон — на всю высоту. Строки — сверху вниз. fg — свой
// цвет подписи (например, спокойно мигающий, SlowBlink); nil — обычный.
func (s Styles) TallButton(st State, label string, current bool, rows int, fg color.Color) []string {
	blank := strings.Repeat(" ", lipgloss.Width(label))
	out := make([]string, rows)
	for i := range out {
		l := blank
		if i == (rows-1)/2 {
			l = label
		}
		out[i] = s.button(st, l, current, fg)
	}
	return out
}

// ButtonFaded — та же кнопка с погасшим текстом: так мигает кнопка,
// которая сейчас выбрана как поле ввода (см. BlinkOn).
func (s Styles) ButtonFaded(st State, label string, current bool) string {
	return s.button(st, label, current, s.Gray[0])
}

func (s Styles) button(st State, label string, current bool, fg color.Color) string {
	bg, c := s.buttonColors(st, current, fg)
	return lipgloss.NewStyle().Foreground(c).Background(bg).Render(" " + label + " ")
}

// buttonColors — фон и цвет подписи кнопки (см. Button); fg — свой цвет
// подписи, nil — обычный.
func (s Styles) buttonColors(st State, current bool, fg color.Color) (bg, c color.Color) {
	bg, c = s.ButtonBg[st], s.Gray[1]
	if current {
		bg, c = s.ButtonBgOn[st], s.Color(st)
		if st == Inactive {
			c = s.Gray[3]
		}
	}
	if fg != nil {
		c = fg
	}
	return bg, c
}

// ButtonColors — фон и цвет подписи кнопки (Button) — для кнопок,
// нарисованных картинкой.
func (s Styles) ButtonColors(st State, current bool) (bg, fg color.Color) {
	return s.buttonColors(st, current, nil)
}

// MarkColors — фон и цвет подписи отмеченной кнопки (Mark) — для кнопок,
// нарисованных картинкой.
func (s Styles) MarkColors(st State) (bg, fg color.Color) {
	return s.buttonColors(st, false, s.Color(st))
}

// Cell — та же кнопка (Button) шириной в те же три знака, но поля —
// половинки клетки (▐ ▌) цвета её фона: кнопки ряда вплотную всё равно
// видны отдельными ячейками, с промежутком в полклетки. Для длинных рядов
// коротких кнопок, которым не хватает места на пробелы (быстрые метки
// 1…0 в map).
func (s Styles) Cell(st State, label string, current bool) string {
	return s.cell(st, label, current, nil)
}

// MarkCell — отмеченная кнопка (Mark) в виде ячейки (Cell).
func (s Styles) MarkCell(st State, label string) string {
	return s.cell(st, label, false, s.Color(st))
}

func (s Styles) cell(st State, label string, current bool, fg color.Color) string {
	bg, c := s.buttonColors(st, current, fg)
	edge := lipgloss.NewStyle().Foreground(bg)
	return edge.Render("▐") + lipgloss.NewStyle().Foreground(c).Background(bg).Render(label) + edge.Render("▌")
}

// Mark — отмеченная кнопка (например, день с событием в календаре): текст
// цвета состояния на тусклом фоне кнопки (ButtonBg). Ярче обычной
// невыбранной кнопки, но тише выбранной (Button с current).
func (s Styles) Mark(st State, label string) string {
	return s.button(st, label, false, s.Color(st))
}

// Level — цвет шкалы уровня (сигнал, заряд…): n из max делений горит.
// Цвета — те же, что у состояний: много — зелёный (как «активно»),
// середина — оранжевый, мало — красный. Пороги выбирает утилита: она
// знает, что для её величины «много».
func (s Styles) Level(n, max int) color.Color {
	switch {
	case n*2 > max:
		return s.Active
	case n*4 > max:
		return s.Paused
	default:
		return s.Alert
	}
}
