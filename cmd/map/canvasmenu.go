package main

import (
	"fmt"
	"time"

	tea "charm.land/bubbletea/v2"

	"magicos/internal/theme"
)

// Меню C — холсты: new · open · rename · duplicate · delete.
//   - new, rename — имя вводится прямо в строке пункта, Enter — готово;
//   - open — список холстов на месте меню, Enter — открыть, Esc — назад;
//   - duplicate — копия открытого холста «имя copy» (открытым остаётся
//     прежний, имя копии — в пояснении);
//   - delete — вопрос «delete?», потом Enter: отмены у удаления холста нет.
// Открытый холст запоминается между запусками.

// canvasItems — пункты меню C: буква и имя.
var canvasItems = []struct{ key, name string }{
	{"n", "new"}, {"o", "open"}, {"r", "rename"}, {"d", "duplicate"}, {"x", "delete"},
}

// canvasUI — меню C: поле имени, список холстов, вопрос, пояснение.
type canvasUI struct {
	editing bool   // вводится имя (у new или rename — по menuSel)
	text    []rune // имя в поле
	picked  time.Time
	list    []string // открыт список холстов (open); nil — нет
	listSel int
	ask     string // «delete?»
	note    string // итог последнего действия или ошибка
	noteErr bool
}

// canvasName — имя открытого холста; "" — нет.
func (m model) canvasName() string {
	if m.cv == nil {
		return ""
	}
	return m.cv.name
}

// openCanvasMenu — меню C.
func (m model) openCanvasMenu() model {
	return m.openMenu(menuCanvas)
}

// useCanvas — открыть холст c (nil — никакой); запоминается.
func (m model) useCanvas(c *canvas) (model, tea.Cmd) {
	if m.cv != c {
		m = m.flushCanvas() // прежний — на диск, пока он ещё открыт
	}
	m.cv = c
	m.cvGen++
	m.sel = 0
	m.hist = history{} // у другого холста — своя история
	m.set.Canvas = m.canvasName()
	return m, m.saveSet()
}

// canvasKey — клавиша в меню C; false — пусть обработает общее меню.
func (m model) canvasKey(msg tea.KeyPressMsg, k string) (model, tea.Cmd, bool) {
	m = m.flushCanvas() // rename, duplicate, delete — с тем, что на экране
	u := &m.cvu
	if u.editing {
		switch k {
		case "enter":
			u.editing = false
			return m.canvasDone(string(u.text))
		case "esc":
			u.editing = false
			return m, nil, true
		}
		if t, ok := theme.EditText(msg, u.text, CanvasMax); ok {
			u.text = t
		}
		return m, nil, true // в поле — только поле
	}
	if u.list != nil {
		switch k {
		case "up":
			u.listSel = (u.listSel + len(u.list) - 1) % max(len(u.list), 1)
		case "down":
			u.listSel = (u.listSel + 1) % max(len(u.list), 1)
		case "enter":
			if len(u.list) == 0 {
				break
			}
			c, err := loadCanvas(u.list[u.listSel])
			if err != nil {
				u.note, u.noteErr, u.list = err.Error(), true, nil
				break
			}
			m.menu, m.cvu = menuNone, canvasUI{}
			mm, cmd := m.useCanvas(c)
			return mm, cmd, true
		case "esc", "backspace":
			u.list = nil // назад к пунктам
		case "q":
			return m, tea.Quit, true
		}
		return m, nil, true
	}
	if u.ask != "" {
		switch k {
		case "enter":
			u.ask = ""
			name := m.canvasName()
			if err := deleteCanvas(name); err != nil {
				u.note, u.noteErr = err.Error(), true
				return m, nil, true
			}
			u.note, u.noteErr = name+" deleted", false
			mm, cmd := m.useCanvas(nil)
			return mm, cmd, true
		case "esc", "backspace":
			u.ask = ""
			return m, nil, true
		case "x":
			return m, nil, true
		}
		u.ask = ""
	}
	i := -1
	for j, it := range canvasItems {
		if k == it.key || k == "shift+"+it.key {
			i = j
		}
	}
	if k == "enter" {
		i = m.menuSel
	}
	if i < 0 {
		return m, nil, false
	}
	m.menuSel = i
	u.note = ""
	switch canvasItems[i].name {
	case "new":
		u.editing, u.picked, u.text = true, time.Now(), nil
		return m, m.keepPulsing(), true
	case "open":
		names, err := listCanvases()
		if err != nil {
			u.note, u.noteErr = err.Error(), true
			return m, nil, true
		}
		u.list, u.listSel = names, 0
		for j, n := range names {
			if n == m.canvasName() {
				u.listSel = j
			}
		}
		if len(names) == 0 {
			u.list, u.note, u.noteErr = nil, "no canvases", false
		}
		return m, nil, true
	}
	if m.cv == nil {
		u.note, u.noteErr = "no canvas", false
		return m, nil, true
	}
	switch canvasItems[i].name {
	case "rename":
		u.editing, u.picked, u.text = true, time.Now(), []rune(m.cv.name)
		return m, m.keepPulsing(), true
	case "duplicate":
		to, err := duplicateCanvas(m.cv.name)
		if err != nil {
			u.note, u.noteErr = err.Error(), true
		} else {
			u.note, u.noteErr = "copy: "+to, false
		}
	case "delete":
		u.ask = "delete?"
	}
	return m, nil, true
}

// canvasDone — имя в поле готово: новый холст или новое имя открытого.
// Пустое имя — ничего.
func (m model) canvasDone(name string) (model, tea.Cmd, bool) {
	u := &m.cvu
	if len([]rune(name)) == 0 {
		return m, nil, true
	}
	switch canvasItems[m.menuSel].name {
	case "new":
		c, err := newCanvas(name)
		if err != nil {
			u.note, u.noteErr = err.Error(), true
			return m, nil, true
		}
		m.menu, m.cvu = menuNone, canvasUI{}
		mm, cmd := m.useCanvas(c)
		return mm, cmd, true
	case "rename":
		if err := renameCanvas(m.cv.name, name); err != nil {
			u.note, u.noteErr = err.Error(), true
			return m, nil, true
		}
		c := *m.cv
		c.name = name
		u.note, u.noteErr = "", false
		mm, cmd := m.useCanvas(&c)
		return mm, cmd, true
	}
	return m, nil, true
}

// canvasMenuItems — пункты меню C или список холстов (open).
func (m model) canvasMenuItems() []menuItem {
	u := m.cvu
	if u.list != nil {
		out := make([]menuItem, len(u.list))
		for i, n := range u.list {
			out[i] = menuItem{name: n, on: n == m.canvasName()}
		}
		return out
	}
	out := make([]menuItem, len(canvasItems))
	for i, it := range canvasItems {
		item := menuItem{key: it.key, name: it.name}
		switch it.name {
		case "new":
			item.on = true
		case "open":
			item.on = true
			if n := m.canvasName(); n != "" {
				item.note = n
			}
		default:
			item.on = m.cv != nil
		}
		if i == m.menuSel {
			switch {
			case u.editing:
				item.name, item.field, item.picked, item.note = it.name+"  "+string(u.text), true, u.picked, ""
			case u.ask != "":
				item.ask = u.ask
			case u.note != "":
				item.note, item.err = u.note, u.noteErr
			}
		}
		out[i] = item
	}
	return out
}

// canvasMenuSel — выбранная строка меню C (в списке — своя).
func (m model) canvasMenuSel() int {
	if m.cvu.list != nil {
		return m.cvu.listSel
	}
	return m.menuSel
}

// canvasHints — подсказки меню C.
func (m model) canvasHints() []theme.KeyHint {
	u := m.cvu
	switch {
	case u.editing:
		return []theme.KeyHint{{Key: "enter", Do: "done"}, {Key: "ctrl+⌫", Do: "clear"}, {Key: "esc", Do: "cancel"}}
	case u.list != nil:
		return []theme.KeyHint{{Key: "↑↓", Do: "move"}, {Key: "enter", Do: "open"}, {Key: "esc", Do: "back"}}
	case u.ask != "":
		return []theme.KeyHint{{Key: "enter", Do: "delete"}, {Key: "esc", Do: "keep"}}
	}
	return []theme.KeyHint{{Key: "↑↓", Do: "move"}, {Key: "enter", Do: "choose"},
		{Key: "n/o/r/d/x", Do: "new/open/rename/duplicate/delete"}, {Key: "esc", Do: "close"}}
}

// canvasTitle — подпись меню C.
func (m model) canvasTitle() string {
	if m.cvu.list != nil {
		return "open"
	}
	return "canvas"
}

// canvasBottom — холст в нижней линии рамки.
func (m model) canvasBottom(st theme.Styles) string {
	if m.cv == nil {
		return st.Dim.Render("no canvas")
	}
	return st.Row.Render(fmt.Sprint(m.cv.name))
}
