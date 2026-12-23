package main

import (
	tea "charm.land/bubbletea/v2"
)

// Два режима приложения — read и write, переключает Ctrl+I. Режим
// выбирает только пользователь: что бы ни случилось внутри Neovim, режим
// не сбивается, пока он сам не нажмёт Ctrl+I. Выбор запоминается между
// запусками.
//
//   - write — Neovim всегда в режиме вставки: текст просто набирается.
//     Вышел из вставки (Esc, Ctrl+C, после команды) — modeLua тут же
//     возвращает его туда же, где он был.
//   - read — обычный режим Neovim, файлы менять нельзя: у буферов
//     выключено 'modifiable', во вставку не войти.
//
// Сторож живёт внутри Neovim (modeLua), а не в Lagezentrum: так он
// срабатывает сразу, на любом пути выхода из вставки, без кадра в чужом
// режиме.

// modeLua — сторож режимов. lagezentrum_mode('write' | 'read') включает
// режим.
const modeLua = `
local mode = 'read'
-- named — в буфере файл. Без файла (no file) — пустой безымянный буфер:
-- его не правят и во вставку в нём не входят ни в каком режиме — работает
-- только командная строка (:e заметка.md).
local function named(buf)
	return vim.api.nvim_buf_get_name(buf) ~= ''
end
local function apply(buf)
	if vim.api.nvim_buf_is_valid(buf) and vim.bo[buf].buftype == '' then
		vim.bo[buf].modifiable = mode == 'write' and named(buf)
	end
end
function _G.lagezentrum_mode(m)
	mode = m
	-- write: выделенное мышью заменяется набранным (select), read:
	-- обычное выделение, буквы — команды.
	vim.o.selectmode = m == 'write' and 'mouse' or ''
	-- write: граница выделения — между знаками, и курсор бывает за
	-- последним знаком строки, как в обычных редакторах; read — как в
	-- Neovim, знак под курсором выделен.
	vim.o.selection = m == 'write' and 'exclusive' or 'inclusive'
	vim.o.virtualedit = m == 'write' and 'onemore' or ''
	lagezentrum_arrows(m == 'write') -- textkeys.lua
	lagezentrum_format_mode(m == 'write') -- format.lua
	for _, b in ipairs(vim.api.nvim_list_bufs()) do apply(b) end
	if m == 'write' and named(0) then
		if vim.fn.mode() == 'n' then vim.cmd('startinsert') end
	else
		vim.cmd('stopinsert')
	end
end
vim.api.nvim_create_autocmd({'BufNew', 'BufReadPost', 'BufEnter'}, {
	callback = function(a) apply(a.buf) end,
})
-- write: открыли файл, когда его не было (:e из no file), — во вставку.
-- Из командной строки Neovim выходит раньше, чем выполняет :e, — тогда
-- буфер ещё без файла, и ModeChanged ниже вставку не включает.
vim.api.nvim_create_autocmd('BufEnter', {callback = function()
	vim.schedule(function()
		if mode == 'write' and named(0) and vim.fn.mode() == 'n' then
			vim.api.nvim_feedkeys('i', 'ni', false)
		end
	end)
end})
-- write: вышли в обычный режим — обратно во вставку. Из вставки — gi:
-- туда, где она кончилась (Esc сдвигает курсор на знак влево), из
-- выделения и прочего — i, где курсор. Клавишами в начало ввода, а не
-- startinsert: тот сработал бы только после следующей клавиши, и она
-- пропала бы как команда обычного режима.
vim.api.nvim_create_autocmd('ModeChanged', {pattern = '*:n', callback = function()
	if mode ~= 'write' or not named(0) then return end
	local old = vim.v.event.old_mode or ''
	vim.api.nvim_feedkeys(old:match('^[iR]') and 'gi' or 'i', 'ni', false)
end})
-- read: во вставку не входим.
vim.api.nvim_create_autocmd('InsertEnter', {callback = function()
	if mode == 'read' or not named(0) then vim.schedule(function() vim.cmd('stopinsert') end) end
end})
`

// modeName — режим для modeLua и подписей.
func modeName(write bool) string {
	if write {
		return "write"
	}
	return "read"
}

// setMode — сказать Neovim текущий режим приложения.
func (m model) setMode() {
	if m.ed != nil {
		m.ed.lua("lagezentrum_mode(...)", modeName(m.set.Write))
	}
}

// toggleMode — Ctrl+I: другой режим; выбор запоминается.
func (m model) toggleMode() (model, tea.Cmd) {
	m.set.Write = !m.set.Write
	m.format.open = false
	m.ed.save() // смена режима — автосохранение
	if m.scr != nil {
		m.scr.clearMessages()
		// Не дожидаясь ответа Neovim: буквы, набранные сразу после
		// Ctrl+I, — уже в новом режиме (keymap.go).
		if _, ok := m.scr.cmdActive(); !ok && m.file != "" {
			m.scr.guessMode(map[bool]string{true: "insert", false: "normal"}[m.set.Write])
		}
	}
	m.setMode()
	return m, m.save()
}

// escKey — Esc в редакторе. В write во вставке Esc не выходит из неё: он
// закрывает меню дополнения (<C-e>), а без меню ничего не делает — иначе
// мелькнул бы обычный режим, пока сторож возвращает вставку.
// Командная строка (Ctrl+O :) закрывается как обычно. ok — Esc разобран.
func (m model) escKey() (model, bool) {
	s := m.scr
	if !m.set.Write || s == nil || s.mode != "insert" {
		return m, false
	}
	if _, ok := s.cmdActive(); ok {
		return m, false
	}
	if s.pum != nil && m.ed != nil {
		m.ed.input("<C-e>")
	}
	return m, true
}

// modeLabel — слово режима в нижней линии: read или write; выделение и
// замена Neovim — своим словом (они бывают в обоих режимах).
func (m model) modeLabel() string {
	if m.scr != nil {
		switch w := m.scr.word(); w {
		case "visual", "select", "replace":
			return w
		}
	}
	return modeName(m.set.Write)
}
