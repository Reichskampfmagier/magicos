package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"magicos/internal/theme"
)

// hints — подсказки клавиш этапа 1 (сортировка, колонки, фильтр — этап 2).
// «h help» здесь нет: theme.HintBar сам подставит его, когда строка не влезет.
func hints() []theme.KeyHint {
	return []theme.KeyHint{
		{Key: "↑↓", Do: "move"},
		{Key: "←", Do: "up"},
		{Key: "→", Do: "open"},
		{Key: "enter", Do: "cd"},
		{Key: "esc", Do: "quit"},
	}
}

// Вид — строки под командой, без боковых линий: сверху путь и позиция,
// снизу подсказки внутри линии (как у superfetch в строчной форме).
func (m model) View() tea.View {
	if m.quit {
		v := tea.NewView("") // пустой кадр — меню стирается
		v.KeyboardEnhancements = theme.Keyboard
		return v
	}
	st := m.st
	w := m.width
	if w <= 0 {
		w = 80
	}

	bar, fits := theme.HintBar(hints(), w-2)
	body := m.body(st, w)
	if m.help && !fits {
		body = nil
		for _, g := range st.HintGrid(hints(), w-2) {
			body = append(body, "  "+g)
		}
	}

	var b strings.Builder
	b.WriteString(m.topLine(st, w))
	b.WriteString("\n")
	for _, r := range body {
		b.WriteString(r + "\n")
	}
	// Подсказки — строка слева с отступом, как в mnt; после них та же
	// линия «─», что наверху, добивается до правого края.
	hintText := "  " + st.Hint.Render(bar)
	b.WriteString(hintText + " " + st.FrameLine(max(w-ansi.StringWidth(hintText)-1, 0)) + "\n")
	b.WriteString(theme.Gap()) // окно чуть выше низа терминала
	v := tea.NewView(b.String())
	v.KeyboardEnhancements = theme.Keyboard // клавиши на любой раскладке
	return v
}

// topLine — верхняя линия: путь (~ вместо дома, длинный путь обрезается
// слева) и позиция справа; между ними — линия «─». Между текстом и линией
// — по одному пробелу (как у superfetch: «─ путь ─────»).
func (m model) topLine(st theme.Styles, w int) string {
	pos := fmt.Sprintf("%d/%d", m.cursor+1, len(m.entries))
	path := displayPath(m.dir)
	maxPath := max(w-ansi.StringWidth(pos)-3, 1) // путь, две прослойки и хотя бы одна «─»
	if n := ansi.StringWidth(path) - maxPath + 1; n > 0 {
		path = ansi.TruncateLeft(path, n, "…")
	}
	gap := max(w-ansi.StringWidth(path)-ansi.StringWidth(pos)-2, 0)
	return path + " " + st.FrameLine(gap) + " " + pos
}

// body — строки содержимого: список; когда он длиннее окна, сверху и
// снизу указатели «↑ N more» / «↓ N more» (как в clock); пустая папка —
// «empty»; не читается — «no access».
func (m model) body(st theme.Styles, w int) []string {
	lo, hi := m.window()
	rows := make([]string, 0, hi-lo+2)
	for i := lo; i < hi; i++ {
		rows = append(rows, m.rowLine(st, w, i))
	}
	if lo > 0 {
		rows = append([]string{moreLine(st, "↑", lo)}, rows...)
	}
	if hi < len(m.entries) {
		rows = append(rows, moreLine(st, "↓", len(m.entries)-hi))
	}
	switch {
	case m.err != "":
		rows = append(rows, "  "+st.Error.Render(m.err))
	case len(m.entries) == 0:
		rows = append(rows, "  "+st.Dim.Render("empty"))
	}
	return rows
}

// rowLine — строка списка: имя; папки — синим, строка под курсором —
// с фоном (как в mnt), фон тянется до правого края окна.
func (m model) rowLine(st theme.Styles, w int, i int) string {
	name := ansi.Truncate(m.entries[i].name, w-2, "…")
	style := st.Row
	if m.entries[i].dir {
		style = style.Foreground(st.Notice)
	}
	if i == m.cursor {
		hl := st.Highlight(theme.Inactive)
		if m.entries[i].dir {
			hl = hl.Foreground(st.Notice)
		}
		pad := max(w-2-ansi.StringWidth(name), 0)
		return "  " + hl.Render(name+strings.Repeat(" ", pad))
	}
	return "  " + style.Render(name)
}

// moreLine — указатель скрытых строк: «↑ 3 more» (как в clock).
func moreLine(st theme.Styles, arrow string, n int) string {
	return "  " + st.Dim.Render(fmt.Sprintf("%s %d more", arrow, n))
}

// displayPath — путь для верхней строки: дом показывается как ~/,
// вложенная папка — ~/имя.
func displayPath(dir string) string {
	home, err := os.UserHomeDir()
	if err == nil && home != "" {
		if dir == home {
			return "~/"
		}
		if rest, ok := strings.CutPrefix(dir, home+string(filepath.Separator)); ok {
			return "~" + string(filepath.Separator) + rest
		}
	}
	return dir
}
