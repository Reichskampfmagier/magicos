package main

import (
	tea "charm.land/bubbletea/v2"
)

// Отмена и возврат: U — отменить, Shift+U — вернуть. История — не копии
// холста, а изменения: какой объект был до и стал после (на холсте в
// тысячи объектов шаг — килобайты, а не мегабайты). Помнится HistoryMax
// шагов; новая правка стирает то, что можно было вернуть. История — у
// открытого холста, при смене холста начинается заново.
//
// X удаляет выбранный объект сразу, без вопроса: есть отмена.

// HistoryMax — сколько шагов помнит отмена.
const HistoryMax = 200

// objChange — изменение одного объекта: before — каким был (nil — не
// было), after — каким стал (nil — удалён), at — его место в списке
// (до изменения — для удалённого, после — для добавленного).
type objChange struct {
	before, after *object
	at            int
}

// edit — шаг истории: изменения одной правки и выбранный объект до и после.
type edit struct {
	changes           []objChange
	selBefore, selAft int
	groups            *[2][]string // группы до и после; nil — не менялись
}

// history — шаги назад (undo) и вперёд (redo).
type history struct {
	undo, redo []edit
}

// apply — изменения ch в холсте c (новый список объектов); reverse —
// назад (отмена). Объект находится по номеру; место — at.
func (c *canvas) apply(ch []objChange, reverse bool) {
	objs := append([]object(nil), c.objs...)
	order := ch
	if reverse { // назад — в обратном порядке
		order = make([]objChange, len(ch))
		for i := range ch {
			order[i] = ch[len(ch)-1-i]
		}
	}
	for _, x := range order {
		from, to := x.before, x.after
		if reverse {
			from, to = to, from
		}
		switch {
		case from == nil && to != nil: // появился
			at := min(max(x.at, 0), len(objs))
			objs = append(objs[:at], append([]object{*to}, objs[at:]...)...)
		case from != nil && to == nil: // исчез
			if i := indexOf(objs, from.ID); i >= 0 {
				objs = append(objs[:i], objs[i+1:]...)
			}
		case from != nil && to != nil: // изменился
			if i := indexOf(objs, from.ID); i >= 0 {
				objs[i] = *to
			}
		}
	}
	c.objs = objs
}

func indexOf(objs []object, id int) int {
	for i, o := range objs {
		if o.ID == id {
			return i
		}
	}
	return -1
}

// record — правка e сделана: в историю, «вернуть» больше нечего.
func (h *history) record(e edit) {
	h.undo = append(h.undo, e)
	if len(h.undo) > HistoryMax {
		h.undo = h.undo[len(h.undo)-HistoryMax:]
	}
	h.redo = nil
}

// commit — правка холста: изменения ch применены, записаны в историю,
// выбран sel; холст — на диск (с задержкой).
func (m model) commit(ch []objChange, sel int) (model, tea.Cmd) {
	if m.cv == nil || len(ch) == 0 {
		return m, nil
	}
	c := *m.cv
	c.apply(ch, false)
	m.cv = &c
	m.hist.record(edit{changes: ch, selBefore: m.sel, selAft: sel})
	m.sel = sel
	m.cvGen++
	return m, m.saveCanvas()
}

// commitGroups — правка групп (и, может быть, объектов ch): шаг истории.
func (m model) commitGroups(groups []string, ch []objChange, sel int) (model, tea.Cmd) {
	if m.cv == nil {
		return m, nil
	}
	c := *m.cv
	before := c.groups
	c.apply(ch, false)
	c.groups = groups
	m.cv = &c
	m.hist.record(edit{changes: ch, selBefore: m.sel, selAft: sel, groups: &[2][]string{before, groups}})
	m.sel = sel
	m.cvGen++
	return m, m.saveCanvas()
}

// undo — отменить последнюю правку (back) или вернуть отменённую.
func (m model) undo(back bool) (model, tea.Cmd) {
	from, to := &m.hist.undo, &m.hist.redo
	if !back {
		from, to = to, from
	}
	if m.cv == nil || len(*from) == 0 {
		return m, nil
	}
	e := (*from)[len(*from)-1]
	*from = (*from)[: len(*from)-1 : len(*from)-1] // копия модели не делит хвост
	*to = append(*to, e)
	c := *m.cv
	c.apply(e.changes, back)
	if e.groups != nil {
		c.groups = e.groups[1]
		if back {
			c.groups = e.groups[0]
		}
	}
	m.cv = &c
	m.sel = e.selAft
	if back {
		m.sel = e.selBefore
	}
	if m.objIndex(m.sel) < 0 {
		m.sel = 0
	}
	m.pcur, m.msel = "", nil // курсор панели — на восстановленный выбор
	m.cvGen++
	return m, m.saveCanvas()
}

// deleteSelected — выбранный объект — прочь (отменяется U); выбор — на
// соседний в списке.
func (m model) deleteSelected() (model, tea.Cmd) {
	i := m.objIndex(m.sel)
	if i < 0 {
		return m, nil
	}
	o := m.cv.objs[i]
	next := 0
	switch {
	case i+1 < len(m.cv.objs):
		next = m.cv.objs[i+1].ID
	case i > 0:
		next = m.cv.objs[i-1].ID
	}
	return m.commit([]objChange{{before: &o, at: i}}, next)
}
