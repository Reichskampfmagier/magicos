-- init.lua — настройки встроенного Neovim (Lagezentrum, isolate.go).
-- Neovim запускается с --clean: конфиг и плагины пользователя не
-- загружаются, вместо них — этот файл. Аргументы — папка базы (полный
-- путь без ссылок, с «/» в конце) и пауза автосохранения в миллисекундах.
local base, autosave = ...
local lz = base .. '.lagezentrum/nvim/'
local o = vim.o

-- Вид: без строки состояния и линейки (режим и позиция — в нижней линии
-- рамки), мягкий перенос строк.
o.laststatus = 0
o.showtabline = 0
o.ruler = false
o.showmode = false
o.showcmd = false
o.shortmess = o.shortmess .. 'I'
o.wrap = true
o.linebreak = true
o.breakindent = true
o.signcolumn = 'auto'   -- поле для меток (marks.go) — только когда они есть
o.mouse = 'a'           -- мышь передаёт Lagezentrum (mouse.go)
o.mousemodel = 'extend' -- правая кнопка — без меню Neovim

-- Ничего расшифрованного вне архива. Системный буфер — только явной
-- командой. Swap, shada и файлы истории правок выключены. То, что Neovim
-- всё же пишет (резервная копия на время записи), — в .lagezentrum/ базы;
-- туда же указывают XDG_* (isolate.go).
o.clipboard = ''
o.swapfile = false
o.undofile = false
o.shada = ''
o.shadafile = 'NONE'
o.backup = false
o.backupdir = lz .. 'backup//'
o.directory = lz .. 'swap//'
o.undodir = lz .. 'undo//'
o.viewdir = lz .. 'view'

-- Только то, что входит в сам Neovim: ни системного конфига
-- (/etc/xdg/nvim), ни плагинов из папок site — их мог поставить любой
-- пакет. init выполняется до загрузки плагинов (Neovim ждёт подключения
-- интерфейса), поэтому это действует уже на неё.
local rt = vim.env.VIMRUNTIME
local keep = {}
for _, dir in ipairs(vim.opt.runtimepath:get()) do
	if dir:sub(1, #rt) == rt or dir:match('/lib/nvim$') then -- в lib — разборщики treesitter
		table.insert(keep, dir)
	end
end
vim.opt.runtimepath = keep
o.packpath = rt

-- Встроенные плагины, которые пишут, удаляют или скачивают в обход
-- запрета записи вне базы, — выключены: файловые менеджеры (netrw, dir),
-- архивы, сеть, скачивание словарей, editorconfig (настройки из файлов
-- вне базы), удалённые плагины.
for _, g in ipairs({
	'loaded_netrw', 'loaded_netrwPlugin', 'loaded_nvim_dir_plugin',
	'loaded_gzip', 'loaded_tarPlugin', 'loaded_zipPlugin', 'loaded_nvim_zip_plugin',
	'loaded_nvim_net_plugin', 'loaded_spellfile_plugin', 'loaded_remote_plugins',
	'loaded_tutor_mode_plugin', 'loaded_man', 'loaded_shada_plugin',
}) do
	vim.g[g] = 1
end
vim.g.editorconfig = false

-- О движении курсора Neovim сообщает сам: строка и столбец в знаках (не
-- в байтах).
local function cursor()
	vim.rpcnotify(0, 'lagezentrum', 'cursor', vim.fn.line('.'), vim.fn.charcol('.'))
end
vim.api.nvim_create_autocmd({'CursorMoved', 'CursorMovedI', 'BufEnter'}, {callback = cursor})
-- Какой файл сейчас открыт: полный путь, '' — без файла. Открыли
-- командой (:e), переименовали (:saveas, :file), закрыли — Lagezentrum
-- узнаёт сам. С номером последнего запроса вкладок (lagezentrum_req,
-- tabs.go): сообщение о старом запросе Lagezentrum узнаёт и не путает с
-- новым.
local function file()
	local b = vim.api.nvim_get_current_buf()
	local name = vim.bo[b].buftype == '' and vim.api.nvim_buf_get_name(b) or ''
	vim.rpcnotify(0, 'lagezentrum', 'file', name, vim.g.lagezentrum_req or 0)
end
vim.api.nvim_create_autocmd({'BufEnter', 'BufFilePost'}, {callback = file})
-- Выделение для замены набранным (select) интерфейс называет так же, как
-- обычное, — visual; какое оно, Neovim сообщает сам.
vim.api.nvim_create_autocmd('ModeChanged', {callback = function()
	vim.rpcnotify(0, 'lagezentrum', 'select', vim.fn.mode():match('^[sS\19]') ~= nil)
end})

-- Запись — только внутри базы и только целиком. Neovim пишет файл
-- поверх старого: обрыв посреди записи оставляет обрезанный файл, без
-- резервной копии (проверено). Поэтому запись перехватывается целиком
-- (*WriteCmd; ошибка в BufWritePre запись не отменяет — тоже проверено):
--   - снаружи базы — отказ словом;
--   - буфер целиком (:w, автосохранение) — во временный файл рядом, на
--     диск (fsync), потом переименованием на место: на месте всегда либо
--     старый файл, либо новый целиком;
--   - часть буфера и дописывание (:1w файл, :w >> файл) — как обычно.
-- Путь — без ссылок: ссылка в базе на файл снаружи — тоже снаружи.
local uv = vim.uv
o.fsync = true
local function real(f)
	local p = vim.fn.fnamemodify(f, ':p')
	if uv.fs_lstat(p) then
		return vim.fn.resolve(p)
	end
	local dir = vim.fn.fnamemodify(p, ':h')
	return vim.fn.resolve(dir):gsub('/$', '') .. '/' .. vim.fn.fnamemodify(p, ':t')
end
function _G.lagezentrum_inside(f)
	return real(f):sub(1, #base) == base
end
-- open — база на месте: в ней служебная папка. Архив закрыли — на месте
-- базы пустая точка монтирования (или ничего), и запись туда легла бы на
-- диск без шифрования: пишем, только пока база на месте.
local function open()
	return uv.fs_stat(base .. '.lagezentrum') ~= nil
end
local function fail(msg)
	msg = tostring(msg):gsub('^Vim%(%a+%):', '')
	vim.api.nvim_echo({{msg}}, true, {err = true})
end

-- own — буферы, чей файл Neovim сейчас заменил сам: проверка времени
-- файла (checktime) молчит и запоминает новое время. Чужие изменения: файл,
-- который здесь не правили, перечитывается сам. Есть несохранённые правки
-- или правки здесь уже записаны в файл (lagezentrum_wrote) — конфликт:
-- чужая программа могла открыть файл раньше и записать поверх нашей
-- версии, не видя её (nano в соседнем окне). Конфликт: Neovim ничего не
-- делает, буфер помечается (lagezentrum_conflict: автосохранение его не
-- пишет, иначе затёрло бы чужую версию), Lagezentrum показывает «changed
-- on disk» и меню reload · keep mine (lagezentrum_resolve). Файл удалили
-- снаружи — буфер как был: удаление — забота дерева.
-- Проверка — раз в секунду (checktime: время и размер открытых файлов).
-- autoread выключен: с ним Neovim перечитывает файл без несохранённых
-- правок сам, не спрашивая FileChangedShell (проверено), и записанные
-- здесь правки молча пропадали бы.
vim.o.autoread = false

-- Под концом текста пусто, без «~».
vim.opt.fillchars:append({eob = ' '})

local own = {}
vim.api.nvim_create_autocmd('FileChangedShell', {callback = function(ev)
	local reason = vim.v.fcs_reason
	if own[ev.buf] or reason == 'deleted' then
		vim.v.fcs_choice = ''
		return
	end
	if not vim.bo[ev.buf].modified and not vim.b[ev.buf].lagezentrum_wrote then
		vim.v.fcs_choice = 'reload'
		return
	end
	vim.v.fcs_choice = ''
	vim.b[ev.buf].lagezentrum_conflict = true
	vim.rpcnotify(0, 'lagezentrum', 'conflict', vim.api.nvim_buf_get_name(ev.buf))
end})

-- replace — записать буфер buf целиком в file: временный файл рядом,
-- fsync, права прежнего файла, переименование, fsync папки.
local function replace(buf, file, bang)
	local target = real(file)
	local name = vim.api.nvim_buf_get_name(buf)
	local mine = name ~= '' and real(name) == target
	local st = uv.fs_stat(target)
	if st and not mine and not bang then
		fail('E13: File exists (add ! to override)')
		return
	end
	local dir = vim.fn.fnamemodify(target, ':h')
	local tmp = dir .. '/.' .. vim.fn.fnamemodify(target, ':t') .. '.' .. vim.fn.getpid() .. '.lagezentrum~'
	local ok, err = pcall(vim.cmd, 'silent keepalt noautocmd write! ' .. vim.fn.fnameescape(tmp))
	if ok and st then
		ok, err = uv.fs_chmod(tmp, st.mode % 4096)
	end
	if ok then
		ok, err = uv.fs_rename(tmp, target)
	end
	if not ok then
		uv.fs_unlink(tmp)
		fail(tostring(err))
		return
	end
	local fd = uv.fs_open(dir, 'r', 0)
	if fd then
		uv.fs_fsync(fd)
		uv.fs_close(fd)
	end
	if mine then
		vim.bo[buf].modified = false
		vim.b[buf].lagezentrum_wrote = true
		own[buf] = true
		pcall(vim.cmd, 'checktime ' .. buf)
		own[buf] = nil
	end
end

local function guard(cmd)
	return function(ev)
		if not lagezentrum_inside(ev.file) then
			fail('write outside base')
			return
		end
		if not open() then
			fail('base closed')
			return
		end
		local bang = vim.v.cmdbang == 1
		vim.api.nvim_buf_call(ev.buf, function()
			if cmd then
				vim.cmd(cmd:format(bang and '!' or '', vim.fn.fnameescape(ev.file)))
			else
				replace(ev.buf, ev.file, bang)
			end
		end)
	end
end
-- nested: проверка времени файла после записи (replace) зовёт
-- FileChangedShell и изнутри :w, иначе без autoread Neovim спросил бы сам.
vim.api.nvim_create_autocmd('BufWriteCmd', {nested = true, callback = guard(nil)})
vim.api.nvim_create_autocmd('FileWriteCmd', {nested = true, callback = guard("keepalt noautocmd '[,']write%s %s")})
vim.api.nvim_create_autocmd('FileAppendCmd', {nested = true, callback = guard("keepalt noautocmd '[,']write%s >> %s")})

-- Автосохранение: после паузы в наборе (autosave мс), при уходе из
-- буфера, по просьбе Lagezentrum (lagezentrum_save: уход фокуса, смена
-- режима, выход) и перед завершением Neovim. Сохраняются файлы с
-- правками; ошибка — словом, как у :w.
-- Пишет напрямую, а не через :update: ошибка, выведенная внутри
-- перехваченной команды, стала бы исключением с трассировкой.
function _G.lagezentrum_save()
	if not open() then
		return -- архив закрыли: писать некуда (Lagezentrum уже завершает Neovim)
	end
	for _, b in ipairs(vim.api.nvim_list_bufs()) do
		local bo = vim.bo[b]
		local name = vim.api.nvim_buf_get_name(b)
		if vim.api.nvim_buf_is_loaded(b) and bo.modified and bo.buftype == '' and name ~= '' and not vim.b[b].lagezentrum_conflict then
			-- Сначала проверить файл: изменили снаружи, пока шла правка, —
			-- конфликт, а не запись поверх чужой версии.
			if not vim.b[b].lagezentrum_conflict then pcall(vim.cmd, 'silent! checktime ' .. b) end
			if vim.b[b].lagezentrum_conflict then
				-- конфликт: ждёт reload · keep mine
			elseif not lagezentrum_inside(name) then
				fail('write outside base')
			else
				vim.api.nvim_buf_call(b, function()
					replace(b, name, false)
				end)
			end
		end
	end
end
-- lagezentrum_resolve — конфликт файла path решён: reload — взять версию с
-- диска, иначе — записать свою поверх.
function _G.lagezentrum_resolve(path, reload)
	local want = vim.fn.resolve(path)
	for _, b in ipairs(vim.api.nvim_list_bufs()) do
		local name = vim.api.nvim_buf_get_name(b)
		if name ~= '' and vim.fn.resolve(name) == want then
			vim.b[b].lagezentrum_conflict = nil
			vim.api.nvim_buf_call(b, function()
				if reload then
					vim.b[b].lagezentrum_wrote = nil -- текст снова тот, что на диске
					local line = vim.fn.line('.')
					vim.cmd('silent! edit!')
					-- Курсор (и место ввода для gi) — в начало той же строки: на
					-- старом месте в байтах он мог оказаться посреди буквы новой
					-- версии, и ввод разрезал бы её (проверено).
					line = math.min(line, vim.api.nvim_buf_line_count(b))
					vim.api.nvim_win_set_cursor(0, {line, 0})
					pcall(vim.api.nvim_buf_set_mark, b, '^', line, 0, {})
				elseif open() then
					replace(b, name, true)
				end
			end)
		end
	end
end
local check = uv.new_timer()
check:start(1000, 1000, vim.schedule_wrap(function()
	if open() then pcall(vim.cmd, 'silent! checktime') end
end))
local pause = uv.new_timer()
vim.api.nvim_create_autocmd({'TextChanged', 'TextChangedI', 'TextChangedP'}, {callback = function()
	pause:stop()
	pause:start(autosave, 0, vim.schedule_wrap(lagezentrum_save))
end})
vim.api.nvim_create_autocmd({'BufLeave', 'FocusLost', 'VimLeavePre'}, {nested = true, callback = function()
	lagezentrum_save()
end})

-- Оболочки нет: через :!, :w !, :r !, :terminal, system() текст ушёл бы
-- внешней программе, а она записала бы его куда угодно. Опция shell
-- указывает в никуда — любой путь к оболочке кончается ошибкой. Команды
-- оболочки, набранные в командной строке, не выполняются вовсе: вместо
-- них — «shell disabled» словом.
o.shell = '/nonexistent/lagezentrum-no-shell'
local shellCmds = {
	['!'] = true, terminal = true, make = true, lmake = true,
	grep = true, lgrep = true, grepadd = true, lgrepadd = true,
}
local function usesShell(line)
	local ok, r = pcall(vim.api.nvim_parse_cmd, line, {})
	if not ok then
		return false
	end
	if shellCmds[r.cmd] then
		return true
	end
	local arg = r.args[1] or ''
	if r.cmd == 'write' and arg:sub(1, 1) == '!' then -- :w !cmd (но не :w! файл)
		return true
	end
	return r.cmd == 'read' and line:find('!', 1, true) ~= nil -- :r !cmd и :r!cmd
end
function _G.lagezentrum_noshell()
	vim.api.nvim_echo({{'shell disabled'}}, true, {err = true})
end

-- Относительный путь в командах с файлом (:e заметка.md, :w, :sp…) — от
-- корня базы, а не от рабочей папки Neovim: она вне архива, и файл
-- оказался бы снаружи.
local fileCmds = {
	edit = true, write = true, saveas = true, split = true, vsplit = true,
	new = true, vnew = true, tabedit = true, tabnew = true, read = true,
	badd = true, drop = true, sview = true, update = true, file = true,
}
local function inBase(line)
	local ok, r = pcall(vim.api.nvim_parse_cmd, line, {})
	if not ok or not fileCmds[r.cmd] or #r.args ~= 1 then
		return nil
	end
	local arg = r.args[1]
	if arg:match('^[/~%%#<$!+]') or arg:match('^%a+://') then
		return nil -- полный путь, домашняя папка, особые имена
	end
	local esc = vim.fn.fnameescape(arg)
	if line:sub(-#esc) ~= esc then
		return nil
	end
	return line:sub(1, #line - #esc) .. vim.fn.fnameescape(base .. arg)
end

-- Enter в командной строке: сначала проверка (оболочка, пути), потом
-- <C-]> — раскрыть сокращение (quit.go), как сделал бы сам Enter.
function _G.lagezentrum_cmdline()
	if vim.fn.getcmdtype() ~= ':' then
		return
	end
	local line = vim.fn.getcmdline()
	if usesShell(line) then
		vim.fn.setcmdline('lua lagezentrum_noshell()')
		return
	end
	local fixed = inBase(line)
	if fixed then
		vim.fn.setcmdline(fixed)
	end
end
for _, key in ipairs({'<CR>', '<NL>', '<kEnter>'}) do
	vim.keymap.set('c', key, '<Cmd>lua lagezentrum_cmdline()<CR><C-]>' .. key)
end
