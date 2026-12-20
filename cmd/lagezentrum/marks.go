package main

import "magicos/internal/theme"

// Своё поверх Neovim: метки Lagezentrum привязаны к тексту через extmark
// и едут вместе с ним, когда выше вставляют или удаляют строки. Рисует
// их Neovim в своей сетке, цвета — группы подсветки из theme (hlGroups).
//
// Пока это проба шага 1.1.6: метка на полях слева от строки и подсветка
// фрагмента в тестовой заметке. Настоящие метки (временные метки
// Berichte и т. п.) пойдут тем же путём.

// marksLua — lagezentrum_demo(word): метка на полях у первой строки с
// word и подсветка самого word. Поле слева появляется только у строк с
// меткой ('signcolumn' auto) и прячется, когда меток нет.
const marksLua = `
local ns = vim.api.nvim_create_namespace('lagezentrum')
function _G.lagezentrum_demo(word, sign)
	vim.api.nvim_buf_clear_namespace(0, ns, 0, -1)
	for i, line in ipairs(vim.api.nvim_buf_get_lines(0, 0, -1, false)) do
		local s, e = line:find(word, 1, true)
		if s then
			vim.api.nvim_buf_set_extmark(0, ns, i - 1, 0, {
				sign_text = sign, sign_hl_group = 'LagezentrumMark',
			})
			vim.api.nvim_buf_set_extmark(0, ns, i - 1, s - 1, {
				end_col = e, hl_group = 'LagezentrumFragment',
			})
			return i
		end
	end
	return 0
end
-- Где метки сейчас: строки с 1, по порядку (для проверок).
function _G.lagezentrum_marks()
	local rows = {}
	for _, m in ipairs(vim.api.nvim_buf_get_extmarks(0, ns, 0, -1, {})) do
		table.insert(rows, m[2] + 1)
	end
	return rows
end
`

// DemoWord — фрагмент тестовой заметки с меткой и подсветкой.
const DemoWord = "подсветка"

// demoMarks — поставить пробные метки в тестовой заметке.
func (m model) demoMarks() {
	if m.ed != nil && m.file == TestFile {
		m.ed.lua("lagezentrum_demo(...)", DemoWord, theme.GlyphActive)
	}
}
