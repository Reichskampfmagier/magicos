-- format.lua — форматирование Markdown в тексте (format.go): что им
-- считается, какие знаки видны, как его поставить и снять.
--
-- Разбор один на всё: блоки (заголовки, абзацы, код) — treesitter markdown,
-- внутри абзаца — markdown_inline и свой поиск ==маркера==, которого в
-- treesitter нет. Разобранный абзац запоминается по тексту: на каждую
-- клавишу разбирается только тот, что изменился.
--
-- Знаки прячутся метками (extmark, conceal): по ним Neovim верно считает
-- перенос строк. Метки постоянные и едут вместе с текстом.
local api, fn, ts = vim.api, vim.fn, vim.treesitter
local ns = api.nvim_create_namespace('lagezentrum_format')
local TYPES = {'b', 'i', 's', 'h', 'c'} -- жирный, курсив, зачёркнутый, маркер, код
local MARK = {b = '**', i = '*', s = '~~', h = '==', c = '`'}
local NODE = {strong_emphasis = 'b', emphasis = 'i', strikethrough = 's', code_span = 'c'}
local writing = false

-- Своё скрытие Neovim прятало бы и ссылки, и рамки кода: оно выключено.
for _, lang in ipairs({'markdown', 'markdown_inline'}) do
	local q = {}
	for _, f in ipairs(ts.query.get_files(lang, 'highlights')) do
		local h = assert(io.open(f))
		table.insert(q, (h:read('*a'):gsub('%(#set! conceal[^)]*%)', '')))
		h:close()
	end
	ts.query.set(lang, 'highlights', table.concat(q, '\n'))
end

---------------------------------------------------------------- разбор

-- inline — элементы абзаца text: {t — тип, s, e — весь элемент, is, ie —
-- без знаков} в байтах с 0, конец не входит; links — ссылки с адресом.
local cache, cached = {}, 0
local function inline(text)
	local hit = cache[text]
	if hit then return hit end
	local out = {links = {}}
	if text:find('[*_~=`%[]') then
		local root = ts.get_string_parser(text, 'markdown_inline'):parse()[1]:root()
		local function walk(n)
			local kind = n:type()
			local t = NODE[kind]
			local _, _, s = n:start()
			local _, _, e = n:end_()
			if kind == 'inline_link' or kind == 'image' then
				table.insert(out.links, {s = s, e = e})
			end
			local child = t == 's' and n:named_child(1)
			if child and child:type() == 'strikethrough' then
				n = child -- ~~x~~ для treesitter — ~ внутри ~
			end
			if t then
				local len = t == 'c' and #text:sub(s + 1, e):match('^`+') or t == 'b' and 2 or 1
				if t == 's' and n == child then len = 2 end
				table.insert(out, {t = t, s = s, e = e, is = s + len, ie = e - len})
			end
			for c in n:iter_children() do walk(c) end
		end
		walk(root)
		local function code(p)
			for _, x in ipairs(out) do
				if x.t == 'c' and p >= x.s and p < x.e then return x.e end
			end
		end
		local from = 1
		while true do
			local s = text:find('==[^%s=]', from)
			if not s then break end
			local skip = code(s - 1)
			local e
			if skip then
				from = skip + 1
			else
				local p = s + 2
				while true do
					local c = text:find('[^%s=]==', p)
					if not c or text:sub(s, c):find('\n', 1, true) then break end
					-- Знак может быть длиннее байта: == ищется после него.
					if not code(c) then e = c + 2 break end
					p = c + 1
				end
				if e then
					table.insert(out, {t = 'h', s = s - 1, e = e, is = s + 1, ie = e - 2})
					from = e + 1
				else
					from = s + 2
				end
			end
		end
		table.sort(out, function(a, b) return a.s < b.s or (a.s == b.s and a.e > b.e) end)
	end
	if cached > 5000 then cache, cached = {}, 0 end
	cache[text], cached = out, cached + 1
	return out
end

local blocks = ts.query.parse('markdown', '[(inline) (pipe_table_cell)] @inline (atx_heading) @heading')

-- trees — деревья файла buf. Разбор всего файла после каждой буквы в длинной
-- заметке заметен (8000 строк — около 10 мс), поэтому rough разрешает взять
-- прежнее дерево: места в нём Neovim сдвигает вместе с текстом. Точное
-- придёт в паузе (reparse).
local SLOW = 1.5 -- мс: разбор дольше — файл длинный
local cost, reparse = {}, vim.uv.new_timer()
local refresh -- ниже: перерисовать метки, когда разбор готов
local function trees(buf, rough)
	local ok, parser = pcall(ts.get_parser, buf, 'markdown')
	if not ok or not parser then return {} end
	if rough and (cost[buf] or 0) > SLOW and not parser:is_valid(true) then
		reparse:stop()
		reparse:start(120, 0, vim.schedule_wrap(function()
			if not api.nvim_buf_is_loaded(buf) then return end
			parser:parse(nil, function(err) -- по частям, не задерживая набор
				if not err then refresh(buf) end
			end)
		end))
		return parser:trees()
	end
	local start = vim.uv.hrtime()
	local fresh = parser:is_valid(true)
	local out = parser:parse()
	if not fresh then cost[buf] = (vim.uv.hrtime() - start) / 1e6 end
	return out or {}
end

-- scan — разметка строк top..bot (с 0, bot не входит): elems — элементы с
-- местами {строка, байт}, heads — заголовки по строке {level, s, e} (знаки
-- # с пробелом), text — по строке {s, e}: где в ней текст абзаца, links.
local function scan(buf, top, bot, rough)
	local r = {elems = {}, heads = {}, text = {}, links = {}}
	for _, tree in pairs(trees(buf, rough)) do
		for id, node in blocks:iter_captures(tree:root(), buf, top, bot) do
			local sr, sc, er, ec = node:range()
			if blocks.captures[id] == 'heading' then
				-- Дерево бывает прежним (trees): верить самой строке.
				local l = api.nvim_buf_get_lines(buf, sr, sr + 1, false)[1] or ''
				local _, ms = node:child(0):range()
				local hashes = l:sub(ms + 1):match('^#+')
				local rest = hashes and l:sub(ms + #hashes + 1)
				if hashes and #hashes <= 6 and (rest == '' or rest:match('^%s')) then
					r.heads[sr] = {level = #hashes, s = ms, e = ms + #hashes + #rest:match('^%s*')}
				end
			else
				local n = api.nvim_buf_line_count(buf)
				if er >= n then er, ec = n - 1, math.huge end
				sr = math.min(sr, er)
				sc = math.min(sc, #api.nvim_buf_get_lines(buf, sr, sr + 1, true)[1])
				ec = math.min(ec, #api.nvim_buf_get_lines(buf, er, er + 1, true)[1])
				if sr == er and ec < sc then ec = sc end
				local lines = api.nvim_buf_get_text(buf, sr, sc, er, ec, {})
				local start, off = {}, 0 -- начало каждой строки в тексте абзаца
				for i, l in ipairs(lines) do
					start[i], off = off, off + #l + 1
					local col = i == 1 and sc or 0
					local lead = i == 1 and 0 or #l:match('^[%s>]*') -- «> » цитаты в продолжении
					r.text[sr + i - 1] = {s = col + lead, e = col + #l}
				end
				local function at(p)
					local i = #start
					while i > 1 and start[i] > p do i = i - 1 end
					return {sr + i - 1, p - start[i] + (i == 1 and sc or 0)}
				end
				local found = inline(table.concat(lines, '\n'))
				for _, x in ipairs(found) do
					table.insert(r.elems, {t = x.t, s = at(x.s), e = at(x.e), is = at(x.is), ie = at(x.ie)})
				end
				for _, x in ipairs(found.links) do table.insert(r.links, {s = at(x.s), e = at(x.e)}) end
			end
		end
	end
	return r
end

local function before(a, b) return a[1] < b[1] or (a[1] == b[1] and a[2] < b[2]) end

local function selecting() return fn.mode():match('^[vVsS\22\19]') ~= nil end
-- region — выделение или курсор: {строка, байт} с 0, конец не входит.
local function region()
	local c = api.nvim_win_get_cursor(0)
	local b = {c[1] - 1, c[2]}
	if not selecting() then return b, b end
	local v = fn.getpos('v')
	local a = {v[2] - 1, v[3] - 1}
	if before(b, a) then a, b = b, a end
	if fn.mode():match('[VS]') then
		return {a[1], 0}, {b[1], #fn.getline(b[1] + 1)}
	end
	return a, b
end

------------------------------------------------------------------ вид

-- Крупные заголовки (heads.go): во сколько раз уровень крупнее текста.
-- Пусто — все обычного размера.
local scales = {}

-- wrap — на сколько строк шириной width ляжет text с переносом по словам;
-- счёт — как у wrapHead в heads.go.
local function wrap(text, width)
	local cs, n, i = fn.split(text, '\\zs'), 0, 1
	local w = {}
	for k, c in ipairs(cs) do w[k] = fn.strdisplaywidth(c) end
	while i <= #cs do
		if cs[i] == ' ' then
			i = i + 1
		else
			local at, j, space = 0, i, nil
			while cs[j] and at + w[j] <= width do
				if cs[j] == ' ' then space = j end
				at, j = at + w[j], j + 1
			end
			if cs[j] and cs[j] ~= ' ' then
				if space then j = space elseif j == i then j = j + 1 end
			end
			n, i = n + 1, j
		end
	end
	return n
end

-- title — заголовок h строки row словами: без #, без скрытых знаков.
local function title(buf, r, row, h)
	local l = api.nvim_buf_get_lines(buf, row, row + 1, false)[1] or ''
	local cut = {}
	for _, x in ipairs(r.elems) do
		if x.s[1] == row and x.e[1] == row then
			table.insert(cut, {x.s[2], x.is[2]})
			table.insert(cut, {x.ie[2], x.e[2]})
		end
	end
	table.sort(cut, function(a, b) return a[1] < b[1] end)
	local out, p = {}, h.e
	for _, c in ipairs(cut) do
		if c[1] >= p then
			table.insert(out, l:sub(p + 1, c[1]))
			p = c[2]
		end
	end
	table.insert(out, l:sub(p + 1))
	return vim.trim((table.concat(out):gsub('%s+', ' '))), #l
end

-- under — сколько пустых строк оставить под заголовком: крупный вид
-- занимает по две строки на каждую свою. Место одно и то же, крупно он
-- сейчас или нет: текст ниже не прыгает.
local function under(text, level)
	if not scales[level] or text == '' then return 0 end
	local win = fn.getwininfo(api.nvim_get_current_win())[1]
	local width = win.width - win.textoff
	return math.max(2 * wrap(text, math.max(math.floor(width / scales[level]), 1)) - wrap(text, width), 0)
end

-- wanted — метки строк top..bot: строка → список {байт, конец, открыт,
-- группа, пустых строк под ней}.
local function wanted(buf, top, bot)
	local r = scan(buf, top, bot, true)
	local a, b
	if writing and buf == api.nvim_get_current_buf() then a, b = region() end
	local rows = {}
	local function add(row, s, e, open, group, pad)
		if row < top or row >= bot or s >= e then return end
		rows[row] = rows[row] or {}
		table.insert(rows[row], {s, e, open, group, pad or 0})
	end
	r.titles = {}
	for row, h in pairs(r.heads) do
		add(row, h.s, h.e, a ~= nil and a[1] <= row and row <= b[1])
		local text, len = title(buf, r, row, h)
		-- Крупно — только заголовок сам по себе, не в списке и не в цитате.
		local pad = h.s == 0 and under(text, h.level) or 0
		add(row, h.e, len, true, 'LagezentrumH' .. h.level, pad)
		if pad > 0 then table.insert(r.titles, {row, h.level, text}) end
	end
	for _, x in ipairs(r.elems) do
		local open = a ~= nil and not before(b, x.s) and not before(x.e, a)
		add(x.s[1], x.s[2], x.is[2], open)
		add(x.ie[1], x.ie[2], x.e[2], open)
		if x.t == 'h' then add(x.is[1], x.is[2], x.ie[2], true, 'LagezentrumHighlight') end
	end
	return rows, r
end

-- paint — привести метки строк top..bot к нужным; те, что уже верны, не
-- трогает.
local function paint(buf, top, bot)
	top, bot = math.max(top, 0), math.min(bot, api.nvim_buf_line_count(buf))
	if top >= bot then return end
	local rows = wanted(buf, top, bot)
	local have, ids = {}, {}
	for _, m in ipairs(api.nvim_buf_get_extmarks(buf, ns, {top, 0}, {bot - 1, -1}, {details = true})) do
		local row, d = m[2], m[4]
		have[row] = have[row] or {}
		ids[row] = ids[row] or {}
		table.insert(have[row], ('%d %d %s %s %d'):format(m[3], d.end_col or -1, tostring(d.conceal == nil), d.hl_group or '', d.virt_lines and #d.virt_lines or 0))
		table.insert(ids[row], m[1])
	end
	for row = top, bot - 1 do
		local want, sig = rows[row] or {}, {}
		for i, m in ipairs(want) do
			sig[i] = ('%d %d %s %s %d'):format(m[1], m[2], tostring(m[3]), m[4] or (m[3] and 'LagezentrumSyntax' or ''), m[5])
		end
		local old = have[row] or {}
		table.sort(sig)
		table.sort(old)
		if table.concat(sig, '|') ~= table.concat(old, '|') then
			for _, id in ipairs(ids[row] or {}) do api.nvim_buf_del_extmark(buf, ns, id) end
			for _, m in ipairs(want) do
				local pad
				for _ = 1, m[5] do
					pad = pad or {}
					table.insert(pad, {{' ', 'LagezentrumHeadPad'}})
				end
				api.nvim_buf_set_extmark(buf, ns, row, m[1], {
					end_col = m[2], conceal = not m[3] and '' or nil,
					hl_group = m[4] or (m[3] and 'LagezentrumSyntax' or nil),
					virt_lines = pad, priority = 200, undo_restore = false,
				})
			end
		end
	end
	return r
end

local function ours(buf) return vim.bo[buf].filetype == 'markdown' and vim.bo[buf].buftype == '' end

-- near — строки на экране с запасом: их метки верны всегда.
local told = ''
local function near(buf)
	if not ours(buf) then return end
	local h = api.nvim_win_get_height(0)
	local r = paint(buf, fn.line('w0') - 1 - h, math.max(fn.line('w$'), fn.line('.')) + h)
	-- Заголовки — Lagezentrum: их картинки готовы до того, как строка
	-- окажется на экране.
	local list = {}
	for _, t in ipairs(r and r.titles or {}) do table.insert(list, {t[2], t[3]}) end
	table.sort(list, function(a, b) return a[1] < b[1] or (a[1] == b[1] and a[2] < b[2]) end)
	local sig = vim.inspect(list)
	if sig ~= told then
		told = sig
		vim.rpcnotify(0, 'lagezentrum', 'heads', list)
	end
end

refresh = function(buf)
	if buf == api.nvim_get_current_buf() then near(buf) end
end

-- sweep — весь файл кусками, между клавишами: высота строк за экраном
-- нужна прокрутке. Кусок — не дольше SLICE: набор его не замечает.
local PART, SLICE = 20, 2e6 -- строк за раз; наносекунд подряд
local turn = {}
local function sweep(buf)
	turn[buf] = (turn[buf] or 0) + 1
	local mine = turn[buf]
	local function part(top)
		if turn[buf] ~= mine or not api.nvim_buf_is_loaded(buf) or not ours(buf) then return end
		local start = vim.uv.hrtime()
		repeat
			paint(buf, top, top + PART)
			top = top + PART
		until top >= api.nvim_buf_line_count(buf) or vim.uv.hrtime() - start > SLICE
		if top < api.nvim_buf_line_count(buf) then vim.defer_fn(function() part(top) end, 5) end
	end
	part(0)
end

-- skip — read: курсор не стоит на скрытых знаках, а идёт дальше, куда шёл.
local seen = {0, 0}
local function skip(buf)
	local c = api.nvim_win_get_cursor(0)
	local row, col = c[1] - 1, c[2]
	if not writing and ours(buf) then
		local back = seen[1] == row and col < seen[2]
		local marks = {}
		for _, m in ipairs(api.nvim_buf_get_extmarks(buf, ns, {row, 0}, {row, -1}, {details = true})) do
			if m[4].conceal then table.insert(marks, {m[3], m[4].end_col}) end
		end
		local len = #api.nvim_buf_get_lines(buf, row, row + 1, true)[1]
		local function leave(p, back)
			local moved = true
			while moved do
				moved = false
				for _, m in ipairs(marks) do
					if p >= m[1] and p < m[2] then p, moved = back and m[1] - 1 or m[2], true end
				end
			end
			if p >= 0 and p < len then return p end
		end
		local to = leave(col, back) or leave(col, not back)
		if to and to ~= col then
			-- Назад — на начало знака, а не на его последний байт.
			local l = api.nvim_buf_get_lines(buf, row, row + 1, true)[1]
			while to > 0 and l:byte(to + 1) >= 0x80 and l:byte(to + 1) < 0xC0 do to = to - 1 end
			api.nvim_win_set_cursor(0, {row + 1, to})
			col = to
		end
	end
	seen = {row, col}
end

local group = api.nvim_create_augroup('lagezentrum_format', {})
local function on(events, f)
	api.nvim_create_autocmd(events, {group = group, callback = function(a)
		if api.nvim_buf_is_valid(a.buf) and a.buf == api.nvim_get_current_buf() then f(a.buf) end
	end})
end
on({'CursorMoved', 'CursorMovedI', 'ModeChanged', 'WinScrolled', 'WinResized'}, function(buf)
	near(buf)
	skip(buf)
end)
local later = vim.uv.new_timer()
on({'TextChanged', 'TextChangedI', 'TextChangedP'}, function(buf)
	near(buf)
	turn[buf] = (turn[buf] or 0) + 1 -- прежний обход устарел
	later:stop()
	later:start(500, 0, vim.schedule_wrap(function() sweep(buf) end))
end)
on({'BufWinEnter', 'FileType'}, function(buf)
	if not ours(buf) then return end
	vim.wo[0][0].conceallevel = 2
	vim.wo[0][0].concealcursor = 'nvic'
	near(buf)
	vim.schedule(function() sweep(buf) end)
end)
-- Ширина другая — под заголовками другое место.
on({'WinResized', 'VimResized'}, function(buf) sweep(buf) end)
function _G.lagezentrum_big(list)
	scales, told = list, ''
	near(api.nvim_get_current_buf())
	sweep(api.nvim_get_current_buf())
end
function _G.lagezentrum_format_mode(write)
	writing = write
	near(api.nvim_get_current_buf())
	skip(api.nvim_get_current_buf())
end

--------------------------------------------------------------- команды

local function class(ch) return ch == '' and 0 or fn.charclass(ch) end

-- chars — знаки строки l в байтах [s, e): {ch, s, e}.
local function chars(l, s, e)
	local out, p = {}, s
	while p < e do
		local b = l:byte(p + 1)
		local n = b >= 0xF0 and 4 or b >= 0xE0 and 3 or b >= 0xC0 and 2 or 1
		table.insert(out, {ch = l:sub(p + 1, p + n), s = p, e = p + n})
		p = p + n
	end
	return out
end

-- word — слово под курсором или вплотную слева от него.
local function word()
	local c = api.nvim_win_get_cursor(0)
	local l = fn.getline(c[1])
	local cs = chars(l, 0, #l)
	local at
	for i, x in ipairs(cs) do
		if x.s <= c[2] and c[2] < x.e and class(x.ch) >= 2 then at = i end
	end
	if not at then
		for i, x in ipairs(cs) do
			if x.e == c[2] and class(x.ch) >= 2 then at = i end
		end
	end
	if not at then return end
	local i, j = at, at
	while i > 1 and class(cs[i - 1].ch) >= 2 do i = i - 1 end
	while j < #cs and class(cs[j + 1].ch) >= 2 do j = j + 1 end
	return {c[1] - 1, cs[i].s}, {c[1] - 1, cs[j].e}
end

-- serialize — знаки list ({ch, st — типы}) обратно в Markdown. at[i] — где
-- в новом тексте i-й знак.
local function serialize(list)
	local toks, open = {}, {}
	local function run(i, t) -- докуда тип t тянется с i-го знака
		local n = 0
		while list[i + n] and list[i + n].st[t] do n = n + 1 end
		return n
	end
	for i = 1, #list + 1 do
		local st = list[i] and list[i].st or {}
		local keep = 0
		while open[keep + 1] and st[open[keep + 1]] do keep = keep + 1 end
		for k = #open, keep + 1, -1 do table.insert(toks, {close = table.remove(open)}) end
		local new = {}
		for _, t in ipairs(TYPES) do
			if st[t] and not vim.tbl_contains(open, t) then table.insert(new, t) end
		end
		table.sort(new, function(a, b) -- длинный — снаружи, код — всегда внутри
			if (a == 'c') ~= (b == 'c') then return b == 'c' end
			local x, y = run(i, a), run(i, b)
			if x ~= y then return x > y end
			return a < b
		end)
		for _, t in ipairs(new) do
			table.insert(open, t)
			table.insert(toks, {open = t})
		end
		if list[i] then table.insert(toks, {ch = list[i].ch, i = i}) end
	end
	-- Знак не может стоять изнутри вплотную к пробелу, а пустой паре быть
	-- незачем.
	local moved = true
	while moved do
		moved = false
		for k = #toks - 1, 1, -1 do
			local a, b = toks[k], toks[k + 1]
			if b then
				if a.open and b.close == a.open then
					table.remove(toks, k + 1)
					table.remove(toks, k)
					moved = true
				elseif (a.open and b.ch and b.ch:match('^%s')) or (b.close and a.ch and a.ch:match('^%s')) then
					toks[k], toks[k + 1] = b, a
					moved = true
				end
			end
		end
	end
	local out, at, len, tick = {}, {}, 0, '`'
	local function put(s) table.insert(out, s) len = len + #s end
	for k, x in ipairs(toks) do
		if x.open == 'c' then -- внутри есть ` — знак длиннее
			local n, cur = 0, 0
			for j = k + 1, #toks do
				if toks[j].close == 'c' then break end
				cur = toks[j].ch == '`' and cur + 1 or 0
				n = math.max(n, cur)
			end
			tick = ('`'):rep(n + 1)
			put(tick .. (toks[k + 1].ch == '`' and ' ' or ''))
		elseif x.close == 'c' then
			put((toks[k - 1].ch == '`' and ' ' or '') .. tick)
		elseif x.open or x.close then
			put(MARK[x.open or x.close])
		else
			at[x.i] = len
			put(x.ch)
		end
	end
	at[#list + 1] = len
	return table.concat(out), at
end

-- styled — типы знаков строки row (l — её текст) по разметке r: {ch, s, e,
-- st}; знаки разметки — с hide.
local function styled(r, row, l)
	local t = r.text[row]
	if not t then return {} end
	local cs = chars(l, t.s, t.e)
	for _, c in ipairs(cs) do
		c.st = {}
		local p, q = {row, c.s}, {row, c.e}
		for _, x in ipairs(r.elems) do
			if not before(p, x.s) and not before(x.e, q) then
				if before(p, x.is) or before(x.ie, q) then c.hide = true else c.st[x.t] = true end
			end
		end
	end
	return cs
end

-- target — на что действует команда: разметка, края и выбранные знаки по
-- строкам; nil — не на что.
local function target()
	local buf = api.nvim_get_current_buf()
	if not ours(buf) or not vim.bo[buf].modifiable then return end
	local a, b = region()
	local r = scan(buf, a[1], b[1] + 1)
	if not before(a, b) then
		local c = a
		a, b = word()
		if not a then -- курсор на знаках у края элемента — весь элемент
			for _, x in ipairs(r.elems) do -- вложенные — позже, берётся последний
				if not before(c, x.s) and not before(x.e, c) then a, b = x.is, x.ie end
			end
		end
		if not a then return end
		r = scan(buf, a[1], b[1] + 1)
	end
	-- Код и ссылка с адресом — целиком: внутри них разметки нет.
	for _, x in ipairs(r.links) do
		if before(a, x.e) and before(x.s, b) then
			if before(x.s, a) and before(b, x.e) then -- слово в подписи ссылки
				local l = api.nvim_buf_get_text(buf, x.s[1], x.s[2], x.e[1], x.e[2], {})
				local close = #l == 1 and l[1]:find('](', 1, true)
				if close and b[2] <= x.s[2] + close - 1 and l[1]:sub(1, 1) == '[' then goto continue end
			end
			if before(x.s, a) then a = x.s end
			if before(b, x.e) then b = x.e end
		end
		::continue::
	end
	local rows, any = {}, false
	for row = a[1], b[1] do
		local l = api.nvim_buf_get_lines(buf, row, row + 1, true)[1]
		local cs = styled(r, row, l)
		for _, c in ipairs(cs) do
			local p, q = {row, c.s}, {row, c.e}
			c.sel = not c.hide and before(p, b) and before(a, q)
			if c.sel and not c.ch:match('^%s') then any = true end
		end
		rows[row] = cs
	end
	if not any then return end
	return {buf = buf, r = r, a = a, b = b, rows = rows}
end

local function each(t, f)
	for row = t.a[1], t.b[1] do
		for _, c in ipairs(t.rows[row]) do
			if c.sel and not c.ch:match('^%s') then f(c) end
		end
	end
end

-- state — какие типы стоят на всём выделении.
local function state(t)
	local st = {}
	for _, k in ipairs(TYPES) do st[k] = t ~= nil end
	if t then
		each(t, function(c)
			for _, k in ipairs(TYPES) do st[k] = st[k] and c.st[k] == true end
		end)
	end
	return st
end

local function notify() vim.rpcnotify(0, 'lagezentrum', 'format', state(target())) end

-- change — поставить (true) или снять (false) типы set на выделенном.
local function change(t, set)
	local buf = t.buf
	-- Строки, куда тянутся задетые элементы: элемент на несколько строк
	-- делится по строкам.
	local lo, hi = t.a[1], t.b[1]
	for _, x in ipairs(t.r.elems) do
		if not before(x.e, t.a) and not before(t.b, x.s) then lo, hi = math.min(lo, x.s[1]), math.max(hi, x.e[1]) end
	end
	local edits = {}
	for row = lo, hi do
		local l = api.nvim_buf_get_lines(buf, row, row + 1, true)[1]
		local cs = t.rows[row] or styled(t.r, row, l)
		-- Выделена часть кода: жирность и прочее — на весь код.
		if set.c == nil then
			local i = 1
			while i <= #cs do
				local j, sel = i, false
				while cs[j] and cs[j].st.c do
					sel = sel or cs[j].sel
					j = j + 1
				end
				for k = i, j - 1 do cs[k].style = sel end
				i = math.max(j, i + 1)
			end
		end
		local from, to -- что переписать: выделенное и всё, чего оно касается
		for _, c in ipairs(cs) do
			if c.sel or c.style then from, to = from or c.s, c.e end
		end
		for _, x in ipairs(t.r.elems) do -- продолжение элемента на других строках
			if x.s[1] ~= x.e[1] and x.s[1] <= row and row <= x.e[1] and not before(x.e, t.a) and not before(t.b, x.s) then
				local s = x.s[1] == row and x.s[2] or t.r.text[row] and t.r.text[row].s
				local e = x.e[1] == row and x.e[2] or t.r.text[row] and t.r.text[row].e
				if s and e then from, to = math.min(from or s, s), math.max(to or e, e) end
			end
		end
		local grown = from ~= nil
		while grown do
			grown = false
			for _, x in ipairs(t.r.elems) do
				if x.s[1] <= row and row <= x.e[1] then
					local s = x.s[1] == row and x.s[2] or t.r.text[row].s
					local e = x.e[1] == row and x.e[2] or t.r.text[row].e
					if s <= to and e >= from and (s < from or e > to) then
						from, to, grown = math.min(from, s), math.max(to, e), true
					end
				end
			end
		end
		if from then
			local list = {}
			for _, c in ipairs(cs) do
				if c.s >= from and c.e <= to and not c.hide then
					if c.sel or c.style then
						for k, v in pairs(set) do c.st[k] = v or nil end
					end
					table.insert(list, c)
				end
			end
			if set.c then -- внутри кода разметки нет: остаётся общее для всего куска
				local common
				for _, c in ipairs(list) do
					if c.sel then
						common = common or vim.deepcopy(c.st)
						for k in pairs(common) do common[k] = c.st[k] end
					end
				end
				for _, c in ipairs(list) do
					if c.sel then c.st = vim.deepcopy(common) end
				end
			end
			local new, at = serialize(list)
			table.insert(edits, {row = row, s = from, e = to, new = new, at = at, list = list})
		end
	end

	-- Проверка: новый текст разбирается так, как задумано. Знаки препинания
	-- вплотную к буквам иногда не дают разметке сработать — тогда лучше
	-- ничего не менять, чем оставить в тексте голые звёздочки.
	for _, x in ipairs(edits) do
		local l = api.nvim_buf_get_lines(buf, x.row, x.row + 1, true)[1]
		local bound = t.r.text[x.row]
		local text = l:sub(bound.s + 1, x.s) .. x.new .. l:sub(x.e + 1, bound.e)
		local found = inline(text)
		for i, c in ipairs(x.list) do
			if not c.ch:match('^%s') then
				local p, st = x.s - bound.s + x.at[i], {}
				for _, y in ipairs(found) do
					if p >= y.is and p < y.ie then st[y.t] = true elseif p >= y.s and p < y.e then st.bad = true end
				end
				for _, k in ipairs(TYPES) do
					if (st[k] or false) ~= (c.st[k] or false) then st.bad = true end
				end
				if st.bad then
					api.nvim_echo({{"can't format here"}}, false, {})
					return
				end
			end
		end
	end

	-- Куда лягут края выделения (или курсор): края — у самого текста.
	local vis, line = selecting(), fn.mode():match('[VS]') ~= nil
	local cur = api.nvim_win_get_cursor(0)
	local v = fn.getpos('v')
	local forward = not vis or not before({cur[1] - 1, cur[2]}, {v[2] - 1, v[3] - 1})
	local function place(p, last)
		for _, x in ipairs(edits) do
			if x.row == p[1] and p[2] >= x.s and p[2] <= x.e then
				if not vis then -- курсор остаётся у своей буквы, внутри знаков
					for i, c in ipairs(x.list) do
						if c.sel and p[2] >= c.s and p[2] < c.e then return {p[1], x.s + x.at[i]} end
					end
					for i, c in ipairs(x.list) do
						if c.sel and p[2] == c.e then return {p[1], x.s + x.at[i] + #c.ch} end
					end
				end
				for i, c in ipairs(x.list) do
					if last and c.e >= p[2] then
						if c.s >= p[2] then return {p[1], x.s + (i > 1 and x.at[i - 1] + #x.list[i - 1].ch or 0)} end
						return {p[1], x.s + x.at[i] + (p[2] - c.s)}
					end
					if not last and c.e > p[2] then return {p[1], x.s + x.at[i] + math.max(p[2] - c.s, 0)} end
				end
				return {p[1], x.s + #x.new}
			elseif x.row == p[1] and p[2] > x.e then
				return {p[1], p[2] + #x.new - (x.e - x.s)}
			end
		end
		return p
	end
	local a, b = region()
	local na, nb = place(a, not vis), place(b, true)
	vim.cmd('let &g:undolevels = &g:undolevels') -- одно действие — один шаг отмены
	for i = #edits, 1, -1 do
		local x = edits[i]
		api.nvim_buf_set_text(buf, x.row, x.s, x.row, x.e, {x.new})
	end
	if not vis then
		api.nvim_win_set_cursor(0, {na[1] + 1, na[2]})
	elseif not line then
		if not forward then na, nb = nb, na end
		lagezentrum_select(na, nb)
	end
	vim.cmd('let &g:undolevels = &g:undolevels')
	near(buf)
end

-- lagezentrum_format — cycle (Ctrl+B), clear или тип: переключить.
function _G.lagezentrum_format(what)
	local t = target()
	if t then
		local st = state(t)
		if what == 'cycle' then
			if st.b and not st.i then
				change(t, {b = false, i = true})
			elseif st.i then
				change(t, {b = false, i = false})
			else
				change(t, {b = true, i = false})
			end
		elseif what == 'clear' then
			change(t, {b = false, i = false, s = false, h = false, c = false})
		else
			change(t, {[what] = not st[what]})
		end
	end
	notify()
end
function _G.lagezentrum_format_state() notify() end

-- lagezentrum_heading — заголовок строк выделения или строки курсора: d = 1
-- — крупнее, -1 — мельче; мельче ###### — обычный текст.
function _G.lagezentrum_heading(d)
	local buf = api.nvim_get_current_buf()
	if not ours(buf) or not vim.bo[buf].modifiable then return end
	local a, b = region()
	local last = b[1]
	if last > a[1] and b[2] == 0 then last = last - 1 end -- край выделения в начале следующей строки
	local r = scan(buf, a[1], last + 1)
	local cur, edits = api.nvim_win_get_cursor(0), {}
	for row = a[1], last do
		local h, t = r.heads[row], r.text[row]
		local l = api.nvim_buf_get_lines(buf, row, row + 1, true)[1]
		local s, e, level
		if h then
			s, e, level = h.s, h.e, h.level
		elseif t then
			s, e, level = t.s, t.s, 0
		elseif a[1] == last and l:match('^%s*$') and not lagezentrum_in_code(row) then
			s, e, level = 0, #l, 0 -- пустая строка: заголовок сейчас наберут
		end
		if s then
			local new = d > 0 and (level == 0 and 6 or math.max(level - 1, 1)) or (level == 0 or level == 6) and 0 or level + 1
			if new ~= level then
				table.insert(edits, {row, s, e, new > 0 and ('#'):rep(new) .. ' ' or ''})
			end
		end
	end
	if #edits == 0 then return end
	local vis, v = selecting(), fn.getpos('v')
	local ends = {{cur[1] - 1, cur[2]}, {v[2] - 1, v[3] - 1}}
	vim.cmd('let &g:undolevels = &g:undolevels')
	for _, x in ipairs(edits) do
		api.nvim_buf_set_text(buf, x[1], x[2], x[1], x[3], {x[4]})
		for _, p in ipairs(ends) do
			if p[1] == x[1] and p[2] >= x[2] then p[2] = math.max(p[2] - (x[3] - x[2]), x[2]) + #x[4] end
		end
	end
	if vis then
		if fn.mode():match('[vs]') then lagezentrum_select(ends[2], ends[1]) end
	else
		api.nvim_win_set_cursor(0, {ends[1][1] + 1, ends[1][2]})
	end
	vim.cmd('let &g:undolevels = &g:undolevels')
	near(buf)
end

-- lagezentrum_in_code — строка row внутри блока кода.
function _G.lagezentrum_in_code(row)
	local ok, n = pcall(ts.get_node, {bufnr = 0, pos = {row, 0}, lang = 'markdown', ignore_injections = true})
	while ok and n do
		if n:type():match('code_block$') then return true end
		n = n:parent()
	end
	return false
end

for key, call in pairs({
	['<C-b>'] = "lagezentrum_format('cycle')",
	['<M-Up>'] = 'lagezentrum_heading(1)', ['<M-Down>'] = 'lagezentrum_heading(-1)',
}) do
	vim.keymap.set({'i', 's'}, key, '<Cmd>lua ' .. call .. '<CR>')
end
