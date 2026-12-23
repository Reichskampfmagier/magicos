package main

import "magicos/internal/theme"

// safe — имя файла для кадра: без управляющих знаков (theme.Safe).
func safe(s string) string { return theme.Safe(s) }

// safeRunes — то же для текста поля ввода (переименование, поиск).
func safeRunes(rs []rune) string { return safe(string(rs)) }
