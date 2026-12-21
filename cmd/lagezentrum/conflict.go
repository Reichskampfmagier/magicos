package main

import (
	"maps"

	tea "charm.land/bubbletea/v2"

	"magicos/internal/theme"
)

// Файл изменили снаружи (другой редактор, синхронизация).
//
// Проверяет Neovim, раз в секунду (init.lua, checktime). Вкладка без
// несохранённых правок перечитывается сама — Lagezentrum об этом и не
// знает. С правками — конфликт: Neovim сообщает о нём (nvimConflictMsg),
// автосохранение этот файл не пишет, а в Lagezentrum:
//   - в нижней линии справа — оранжевое ровное «changed on disk» (Paused:
//     остановлено на полпути, ждёт решения);
//   - у вкладки не текущей — имя оранжевым;
//   - пока такой файл в редакторе — над текстом меню reload · keep mine:
//     reload — взять версию с диска (свои правки пропадут), keep mine —
//     записать свою поверх. Буква — сразу, ↑↓ и Enter — как в других
//     меню. Пока не выбрано, клавиши редактору не идут: правка поверх
//     чужой версии только запутала бы. Вкладки, дерево и выход работают.

// nvimConflictMsg — файл с правками изменили снаружи: полный путь.
type nvimConflictMsg struct{ path string }

// conflictItems — пункты меню конфликта.
var conflictItems = []winItem{{key: "r", name: "reload", plain: true}, {key: "k", name: "keep mine", plain: true}}

// conflict — файл с конфликтом: запомнить (пути от корня базы).
func (m model) conflict(msg nvimConflictMsg) model {
	p := m.relFile(msg.path)
	if p == "" || m.conflicts[p] {
		return m
	}
	m.conflicts = maps.Clone(m.conflicts)
	if m.conflicts == nil {
		m.conflicts = map[string]bool{}
	}
	m.conflicts[p] = true
	m.conflictSel = 0
	return m
}

// inConflict — файл в редакторе с конфликтом: меню открыто.
func (m model) inConflict() bool { return m.file != "" && m.conflicts[m.file] }

// conflictKey — клавиша меню конфликта.
func (m model) conflictKey(k string) (model, tea.Cmd) {
	switch k {
	case "up":
		m.conflictSel = 0
	case "down":
		m.conflictSel = 1
	case "enter", "space":
		return m.resolve(m.conflictSel == 0), nil
	case "r":
		return m.resolve(true), nil
	case "k":
		return m.resolve(false), nil
	}
	return m, nil
}

// resolve — конфликт файла в редакторе решён: reload — версия с диска,
// иначе — своя поверх.
func (m model) resolve(reload bool) model {
	if m.ed == nil || m.nvimDown {
		return m
	}
	m.ed.lua("lagezentrum_resolve(...)", m.fullPath(m.file), reload)
	return m.forget(m.file)
}

// forget — у файла p больше нет конфликта (решён, закрыт, удалён).
func (m model) forget(p string) model {
	if m.conflicts[p] {
		m.conflicts = maps.Clone(m.conflicts)
		delete(m.conflicts, p)
	}
	return m
}

// conflictBox — меню конфликта окном над текстом.
func (m model) conflictBox(st theme.Styles) []string {
	return winBox(st, "changed on disk", conflictItems, m.conflictSel)
}

// conflictHints — подсказки меню конфликта.
func conflictHints() []theme.KeyHint {
	return []theme.KeyHint{{Key: "r", Do: "reload"}, {Key: "k", Do: "keep mine"}}
}
