# ex — строчный проводник MagicOS (программа minicommander). Enter переводит
# терминал в папку, где остановился проводник; Esc — нет.
#
# Подключение: одна строка в ~/.bashrc:
#
#	source /usr/share/magicos/ex.bash
#
# Функция перекрывает чужой /usr/bin/ex (редактор ed) в интерактивной
# оболочке; скрипты не задевает.
ex() {
	local tmp dir
	tmp=$(mktemp) || return 1
	minicommander "$tmp"
	dir=$(cat "$tmp" 2>/dev/null)
	rm -f "$tmp"
	[ -n "$dir" ] && cd -- "$dir"
}