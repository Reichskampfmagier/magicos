# MagicOS: после входа в консоли на первом терминале (tty1) сразу запускается sway. На других терминалах
# (ctrl+alt+F2…) — обычная консоль: если sway не запускается, там можно войти и разобраться. Для root sway не
# запускается. Выход из sway возвращает в обычную консоль на tty1, система не выходит.
if [ -z "$WAYLAND_DISPLAY" ] && [ -z "$DISPLAY" ] && [ "$XDG_VTNR" = 1 ] && [ "$(id -u)" -ne 0 ] &&
	command -v sway >/dev/null; then
	# В виртуальной машине часто нет видеокарты с ускорением: тогда sway рисует программно.
	if systemd-detect-virt --vm -q; then
		export WLR_RENDERER_ALLOW_SOFTWARE=1 WLR_NO_HARDWARE_CURSORS=1
	fi
	# Драйвер NVIDIA sway официально не поддерживает и без этого флага не запускается.
	if [ -d /sys/module/nvidia ]; then
		sway --unsupported-gpu
	else
		sway
	fi
fi
