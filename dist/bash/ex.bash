# ex — строчный проводник MagicOS (программа minicommander). Enter переводит
# терминал в папку, где остановился проводник; Esc — нет.
#
# Подключается через /usr/share/magicos/shellrc: строку подключения ставит
# в ~/.bashrc или ~/.zshrc aliastool --ensure при входе в сеанс.
#
# Функция перекрывает чужой /usr/bin/ex (построчный режим vi) в интерактивной
# оболочке; скрипты не задевает.
ex() {
	local tmp dir
	tmp=$(mktemp) || return 1
	minicommander "$tmp"
	dir=$(cat "$tmp" 2>/dev/null)
	rm -f "$tmp"
	[ -n "$dir" ] && cd -- "$dir"
}