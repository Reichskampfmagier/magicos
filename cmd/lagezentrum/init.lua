-- init.lua — настройки встроенного Neovim (Lagezentrum, isolate.go).
-- Neovim запускается с --clean: конфиг и плагины пользователя не
-- загружаются, вместо них — этот файл. Аргумент — папка базы: полный
-- путь без ссылок, с «/» в конце.
local base = ...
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
-- Выделение для замены набранным (select) интерфейс называет так же, как
-- обычное, — visual; какое оно, Neovim сообщает сам.
vim.api.nvim_create_autocmd('ModeChanged', {callback = function()
	vim.rpcnotify(0, 'lagezentrum', 'select', vim.fn.mode():match('^[sS\19]') ~= nil)
end})

-- Запись только внутри базы. Ошибка в BufWritePre запись не отменяет
-- (проверено), поэтому запись перехватывается целиком (*WriteCmd):
-- внутри базы она идёт как обычно, снаружи — отказ словом. Путь — без
-- ссылок: ссылка в базе на файл снаружи — тоже снаружи.
local function real(f)
	local p = vim.fn.fnamemodify(f, ':p')
	if vim.uv.fs_lstat(p) then
		return vim.fn.resolve(p)
	end
	local dir = vim.fn.fnamemodify(p, ':h')
	return vim.fn.resolve(dir):gsub('/$', '') .. '/' .. vim.fn.fnamemodify(p, ':t')
end
function _G.lagezentrum_inside(f)
	return real(f):sub(1, #base) == base
end
local function guard(cmd)
	return function(ev)
		if not lagezentrum_inside(ev.file) then
			vim.api.nvim_echo({{'write outside base'}}, true, {err = true})
			return
		end
		local bang = vim.v.cmdbang == 1 and '!' or ''
		vim.api.nvim_buf_call(ev.buf, function()
			vim.cmd(cmd:format(bang, vim.fn.fnameescape(ev.file)))
		end)
	end
end
vim.api.nvim_create_autocmd('BufWriteCmd', {callback = guard('keepalt noautocmd write%s %s')})
vim.api.nvim_create_autocmd('FileWriteCmd', {callback = guard("keepalt noautocmd '[,']write%s %s")})
vim.api.nvim_create_autocmd('FileAppendCmd', {callback = guard("keepalt noautocmd '[,']write%s >> %s")})
