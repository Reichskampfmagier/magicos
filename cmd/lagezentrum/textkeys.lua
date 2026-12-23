-- textkeys.lua — клавиши текста как в обычных редакторах (textkeys.go).
-- Выделение живёт в Neovim: в write это select (набранное заменяет
-- выделенное), в read — visual. Клавиши у них — отдельно (s и x), а не
-- разом (v): после общей Neovim снятое выделяет снова (:help gV).
local api, fn = vim.api, vim.fn
vim.o.whichwrap = 'b,s,<,>,[,]' -- стрелки переходят через край строки

local function line(l) return api.nvim_buf_get_lines(0, l - 1, l, true)[1] end
-- pos — курсор: строка с 1, байт с 0; у конца строки байт — её длина.
local function pos() return fn.line('.'), fn.col('.') - 1 end
local function go(l, c) api.nvim_win_set_cursor(0, {l, c}) end

-- step — граница знака рядом с байтом c строки s.
local function step(s, c, d)
	local i = fn.charidx(s, c)
	if i < 0 then i = fn.strchars(s, true) end
	local b = fn.byteidx(s, i + d)
	return b < 0 and #s or b
end

local moves = {}
function moves.left()
	local l, c = pos()
	if c > 0 then go(l, step(line(l), c, -1)) elseif l > 1 then go(l - 1, #line(l - 1)) end
end
function moves.right()
	local l, c = pos()
	if c < #line(l) then go(l, step(line(l), c, 1)) elseif l < fn.line('$') then go(l + 1, 0) end
end
-- word — по словам: влево — к началу слова, вправо — за его конец; в конце
-- строки — на соседнюю.
local function class(s, c)
	local ch = s:sub(c + 1, step(s, c, 1))
	return fn.charclass(ch)
end
function moves.wordleft()
	local l, c = pos()
	if c == 0 then return moves.left() end
	local s = line(l)
	while c > 0 and class(s, step(s, c, -1)) == 0 do c = step(s, c, -1) end
	if c > 0 then
		local k = class(s, step(s, c, -1))
		while c > 0 and class(s, step(s, c, -1)) == k do c = step(s, c, -1) end
	end
	go(l, c)
end
function moves.wordright()
	local l, c = pos()
	local s = line(l)
	if c >= #s then return moves.right() end
	while c < #s and class(s, c) == 0 do c = step(s, c, 1) end
	if c < #s then
		local k = class(s, c)
		while c < #s and class(s, c) == k do c = step(s, c, 1) end
	end
	go(l, c)
end
-- Вверх, вниз, к краю — по строкам на экране: абзац перенесён на несколько.
-- noautocmd: иначе сторож write (appmode.go) видел бы внутри normal! обычный
-- режим и отвечал клавишей «i», которая выполнялась бы там же, — без конца:
-- Neovim зависал и съедал всю память.
-- В select буквы заменили бы выделенное: <C-g> — на время в visual.
local function normal(keys)
	local g = fn.mode():match('^[sS\19]') and '<C-g>' or ''
	vim.cmd('noautocmd normal! ' .. api.nvim_replace_termcodes(g .. keys .. g, true, true, true))
end
function moves.home() normal('g0') end
moves['end'] = function()
	normal('g$')
	-- Последняя строка абзаца на экране — за последний знак.
	local l, c = pos()
	local s = line(l)
	if c < #s and step(s, c, 1) >= #s then go(l, #s) end
end
function moves.up()
	local l, c = pos()
	normal('gk')
	local l2, c2 = pos()
	if l == l2 and c == c2 then go(l, 0) end -- выше некуда — к началу
end
function moves.down()
	local l, c = pos()
	normal('gj')
	local l2, c2 = pos()
	if l == l2 and c == c2 then go(l, #line(l)) end
end
function moves.top() go(1, 0) end
function moves.bottom() go(fn.line('$'), #line(fn.line('$'))) end
function moves.pageup() normal('<C-b>') end
function moves.pagedown() normal('<C-f>') end

-- shift — выделение начато клавишами с Shift (а не v): стрелка без Shift
-- его снимает.
local shift = false
api.nvim_create_autocmd('ModeChanged', {pattern = '[vVsS\22\19]*:[^vVsS\22\19]*', callback = function() shift = false end})
local function visual() return fn.mode():match('^[vVsS\22\19]') ~= nil end

function _G.lagezentrum_move(name)
	moves[name]()
end
function _G.lagezentrum_shift(name)
	shift = true
	moves[name]()
end
local function ordered()
	local a, b = fn.getpos('v'), fn.getpos('.')
	if a[2] > b[2] or (a[2] == b[2] and a[3] > b[3]) then a, b = b, a end
	return a, b
end
-- collapse — снять выделение: влево — у начала, вправо — у конца, остальное
-- — сдвинуться от того края, куда идём. Режим закрывает <Esc> после неё.
function _G.lagezentrum_collapse(name)
	local a, b = ordered()
	local back = name == 'left' or name == 'up' or name == 'home' or name == 'wordleft' or name == 'top' or name == 'pageup'
	local to = back and a or b
	go(to[2], to[3] - 1)
	if name ~= 'left' and name ~= 'right' then moves[name]() end
end
local keys = {
	Left = 'left', Right = 'right', Up = 'up', Down = 'down', Home = 'home', End = 'end',
	PageUp = 'pageup', PageDown = 'pagedown',
	['C-Left'] = 'wordleft', ['C-Right'] = 'wordright', ['C-Home'] = 'top', ['C-End'] = 'bottom',
}
local map = vim.keymap.set
for key, name in pairs(keys) do
	local plain = '<' .. key .. '>'
	local shifted = key:sub(1, 2) == 'C-' and '<C-S-' .. key:sub(3) .. '>' or '<S-' .. key .. '>'
	local call = function(f) return ("<Cmd>lua lagezentrum_%s('%s')<CR>"):format(f, name) end
	if name ~= 'pageup' and name ~= 'pagedown' then
		map('i', plain, function() -- в меню дополнения стрелки — его
			return fn.pumvisible() == 1 and plain or call('move')
		end, {expr = true})
	end
	map({'x', 's'}, shifted, call('shift'))
	-- Дальше — та же клавиша, уже в выделении.
	map('i', shifted, '<C-o>gh' .. shifted, {remap = true})
	map('n', shifted, 'v' .. shifted, {remap = true})
end
-- Стрелка без Shift в выделении. write: снимает его. read: выделяли через
-- v — меняет его, как в Neovim.
function _G.lagezentrum_visual(name)
	if not shift then return moves[name]() end
	lagezentrum_collapse(name)
	api.nvim_feedkeys(api.nvim_replace_termcodes('<Esc>', true, true, true), 'ni', false)
end
function _G.lagezentrum_arrows(write)
	for key, name in pairs(keys) do
		local f = write and 'collapse' or 'visual'
		map({'x', 's'}, '<' .. key .. '>', ("<Cmd>lua lagezentrum_%s('%s')<CR>"):format(f, name) .. (write and '<Esc>' or ''))
	end
end
lagezentrum_arrows(false)
map('n', '<Up>', function() return vim.v.count == 0 and 'gk' or 'k' end, {expr = true})
map('n', '<Down>', function() return vim.v.count == 0 and 'gj' or 'j' end, {expr = true})

-- lagezentrum_select — выделить от a до b ({строка с 0, байт}), курсор — у b;
-- выделение уже есть.
function _G.lagezentrum_select(a, b)
	go(a[1] + 1, a[2])
	normal('o')
	go(b[1] + 1, b[2])
end

-- Ctrl+A — выделить всё: курсор — в конце текста.
map('i', '<C-a>', "<Cmd>lua lagezentrum_move('top')<CR><C-o>gh<Cmd>lua lagezentrum_shift('bottom')<CR>")
map('n', '<C-a>', "<Cmd>lua lagezentrum_move('top')<CR>v<Cmd>lua lagezentrum_shift('bottom')<CR>")
map({'x', 's'}, '<C-a>', "<Cmd>lua lagezentrum_all()<CR>")
function _G.lagezentrum_all()
	moves.top()
	normal('o')
	lagezentrum_shift('bottom')
end

-- Копировать и вырезать: текст уходит в Lagezentrum, регистры Neovim ни
-- при чём.
local function selected()
	return table.concat(fn.getregion(fn.getpos('v'), fn.getpos('.'), {type = ({s = 'v', S = 'V', ['\19'] = '\22'})[fn.mode()] or fn.mode()}), '\n')
end
function _G.lagezentrum_copy()
	local text = selected()
	if text == '' then return end
	vim.rpcnotify(0, 'lagezentrum', 'copy', text)
end
map({'x', 's'}, '<C-c>', '<Cmd>lua lagezentrum_copy()<CR>')
-- Стирает клавиша, а не normal!: выделение кончается, и это должен увидеть
-- сторож write.
map('x', '<C-x>', '<Cmd>lua lagezentrum_copy()<CR>"_d')
map('s', '<C-x>', '<Cmd>lua lagezentrum_copy()<CR><C-g>"_d')
map('i', '<C-c>', '<Nop>') -- без выделения копировать нечего
map('i', '<C-x>', '<Nop>')

-- Отмена — по словам и паузам: write — одна долгая вставка, и без разрывов
-- отменялось бы всё, что набрано с её начала.
-- Разрыв — <C-g>u: после пробела (со следующего слова) и после паузы.
local pause = 1000 -- мс
local function split()
	if fn.mode(1) == 'i' then
		api.nvim_feedkeys(api.nvim_replace_termcodes('<C-g>u', true, true, true), 'ni', false)
	end
end
-- Набрали вместо выделенного: стёртое и набранное — один шаг, хотя для
-- Neovim их два.
local tick
api.nvim_create_autocmd('ModeChanged', {pattern = '*:[sS\19]*', callback = function() tick = vim.b.changedtick end})
local idle = vim.uv.new_timer()
api.nvim_create_autocmd('InsertCharPre', {callback = function()
	if tick and tick ~= vim.b.changedtick then pcall(vim.cmd, 'undojoin') end
	tick = nil
	if vim.v.char:match('^%s') then split() end
	idle:stop()
	idle:start(pause, 0, vim.schedule_wrap(split))
end})
-- Курсор после отмены — у конца того, что изменилось.
local function lines() return api.nvim_buf_get_lines(0, 0, -1, true) end
function _G.lagezentrum_undo(cmd)
	local old = lines()
	vim.cmd('silent ' .. cmd)
	local new = lines()
	local i, j = #old, #new
	while i > 0 and j > 0 and old[i] == new[j] do i, j = i - 1, j - 1 end
	if i == 0 and j == 0 then return end
	if j == 0 then return go(1, 0) end
	local a, b = i > 0 and old[i] or '', new[j]
	local p, x, y = 0, #a, #b
	while p < x and p < y and a:byte(p + 1) == b:byte(p + 1) do p = p + 1 end
	while x > p and y > p and a:byte(x) == b:byte(y) do x, y = x - 1, y - 1 end
	while y < #b and b:byte(y + 1) >= 0x80 and b:byte(y + 1) < 0xC0 do y = y + 1 end -- не посреди буквы
	go(j, y)
end
for key, cmd in pairs({['<C-z>'] = 'undo', ['<C-S-Z>'] = 'redo'}) do
	local call = ("<Cmd>lua lagezentrum_undo('%s')<CR>"):format(cmd)
	map('i', key, call)
	map('s', key, '<Esc>' .. call)
end

-- Вставка: у курсора или вместо выделения; одним шагом отмены.
function _G.lagezentrum_paste(text)
	local mode = fn.mode()
	if mode ~= 'c' then vim.cmd('let &g:undolevels = &g:undolevels') end -- прежнее — отдельный шаг
	if not visual() then
		api.nvim_paste(text, true, -1)
		split()
		return
	end
	local a, b = ordered()
	local al, ac, bl, bc = a[2], a[3] - 1, b[2], b[3] - 1
	if mode == 'V' or mode == 'S' then ac, bc = 0, #line(bl) end -- тройной щелчок: строки целиком
	local new = vim.split(text, '\n', {plain = true})
	api.nvim_buf_set_text(0, al - 1, ac, bl - 1, math.min(bc, #line(bl)), new)
	go(al + #new - 1, #new[#new] + (#new == 1 and ac or 0))
	api.nvim_feedkeys(api.nvim_replace_termcodes('<Esc>', true, true, true), 'ni', false)
end
