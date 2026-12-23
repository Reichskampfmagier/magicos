# MagicOS — набор утилит поверх Arch Linux в одном стиле.
# Собирается прямо из этого репозитория: makepkg -si
pkgname=magicos
pkgver=r57.f8fe488
pkgrel=1
pkgdesc='MagicOS utilities on top of Arch Linux: login screen, clock, mnt, wifi, powermenu, layouttool, intrusive, map, launch, clip, volume, screenspy, superfetch, defapp, ex, arkancrypt, lagezentrum'
arch=('x86_64')
license=('unknown' 'CC-BY-4.0') # MagicOS — ещё не выбрана; база стран DB-IP (её качает geoip-update) — CC BY 4.0
depends=(
	'magicos-keyring'                                             # ключ подписи пакетов MagicOS для pacman
	'systemd'                                                     # всё: службы, resolved
	'iwd' 'polkit'                                                # wifi, powermenu
	'pacman-contrib'                                              # powermenu: checkupdates
	'wireguard-tools' 'iptables'                                  # wifi: vpn
	'udisks2' 'util-linux'                                        # mnt
	'btrfs-progs'                                                 # arkancrypt: btrfs внутри архива (mkfs.btrfs у udisks2)
	'cryptsetup' 'tar' 'zstd'                                     # arkancrypt: пароль и ключ восстановления, бэкап
	'kitty' 'sway' 'fontconfig' 'pipewire-audio' 'sound-theme-freedesktop' # clock; kitty — и map (графика kitty), и компактный терминал
	'superfile'                                                   # проводник (win+e)
	'xdg-utils'                                                   # minicommander: F открывает файл (xdg-open)
	'xkeyboard-config'                                            # layouttool: список раскладок
	'greetd' 'cage'                                               # экран входа: greetd, в нём cage и kitty с greeter
	'quickshell'                                                  # графический слой: круговое меню раскладок, рамки и блокировка intrusive
	'wlsunset'                                                    # intrusive: ужелтение экрана (night light в sleep-saver)
	'pipewire-pulse' 'libpulse' 'wireplumber'                     # volume: pactl и parec, wpctl
	'pipewire-jack'                                               # ffmpeg (screenspy) просит jack: без этого pacman берёт jack2, а он конфликтует с PipeWire
	'gpu-screen-recorder' 'grim' 'slurp' 'wl-clipboard' 'swappy'  # screenspy: повтор и запись, скриншоты, буфер, редактор
	'cliphist'                                                    # clip: история буфера обмена
	'libnotify' 'xdg-user-dirs' 'glib2'                           # screenspy: уведомления, папки XDG, корзина (gio trash)
	'dmidecode'                                                     # superfetch: планки памяти (R — только с root, через pkexec)
	'neovim>=0.13.0'                                              # lagezentrum: встроенный редактор (версия — из репозиториев Arch, на ней проверено)
	'yay'                                                         # помощник AUR: yay-bin из репозитория MagicOS (собранный из AUR yay тоже подходит)
)
optdepends=('networkmanager: everything except Wi-Fi and WireGuard VPN (wired, bridges, other VPNs)')
makedepends=('go' 'git')
backup=('etc/iwd/main.conf')
install=magicos.install

pkgver() {
	cd "$startdir"
	printf 'r%s.%s' "$(git rev-list --count HEAD)" "$(git rev-parse --short=7 HEAD)"
}

build() {
	cd "$startdir"
	# Как велят правила Arch для Go: PIE, без путей сборки, модули — только как в go.sum.
	export CGO_CPPFLAGS="$CPPFLAGS" CGO_CFLAGS="$CFLAGS" CGO_CXXFLAGS="$CXXFLAGS" CGO_LDFLAGS="$LDFLAGS"
	export GOFLAGS='-buildmode=pie -trimpath -mod=readonly -modcacherw'
	for c in greeter clock clockd mnt wifi wifi-pass vpn-conf geoip-update powermenu power-conf layouttool intrusive map launch clip volume screenspy superfetch superfetch-helper defapp aliastool minicommander arkancrypt lagezentrum; do
		go build -o "$srcdir/bin/$c" "./cmd/$c"
	done
}

check() {
	cd "$startdir"
	# Не ./...: makepkg кладёт src/ и pkg/ в этот же каталог, Go в них не нужен.
	go test ./cmd/... ./internal/...
}

package() {
	cd "$startdir"

	# Программы.
	install -Dm755 "$srcdir/bin/clock" "$pkgdir/usr/bin/magicos-clock"
	install -Dm755 "$srcdir/bin/clockd" "$pkgdir/usr/bin/magicos-clockd"
	install -Dm755 "$srcdir/bin/mnt" "$pkgdir/usr/bin/mnt"
	install -Dm755 "$srcdir/bin/defapp" "$pkgdir/usr/bin/defapp" # приложение по умолчанию для типа файла
	install -Dm755 "$srcdir/bin/aliastool" "$pkgdir/usr/bin/aliastool" # алиасы шелла: блок-маркер в rc-файле
	install -Dm755 "$srcdir/bin/minicommander" "$pkgdir/usr/bin/minicommander" # строчный проводник ex
	install -Dm755 "$srcdir/bin/arkancrypt" "$pkgdir/usr/bin/arkancrypt" # зашифрованный архив: LUKS2 в файле через udisks2
	install -Dm755 "$srcdir/bin/lagezentrum" "$pkgdir/usr/bin/lagezentrum" # база знаний в архиве: окно открывает лаунчер (lagezentrum.desktop)
	ln -s lagezentrum "$pkgdir/usr/bin/lage" # короткая команда запуска
	install -Dm644 dist/bash/ex.bash "$pkgdir/usr/share/magicos/ex.bash" # функция ex (строчный проводник)
	install -Dm644 dist/bash/shellrc "$pkgdir/usr/share/magicos/shellrc" # оболочка MagicOS: подключает aliastool --ensure
	install -Dm755 "$srcdir/bin/wifi" "$pkgdir/usr/bin/wifi"
	install -Dm755 "$srcdir/bin/layouttool" "$pkgdir/usr/bin/layouttool"
	install -Dm755 "$srcdir/bin/intrusive" "$pkgdir/usr/bin/intrusive"
	install -Dm755 "$srcdir/bin/map" "$pkgdir/usr/bin/map" # карта: данные и холсты — в XDG-папках пользователя
	install -Dm755 "$srcdir/bin/volume" "$pkgdir/usr/bin/volume" # звук: окно — служба magicos-volume, win+shift+v
	install -Dm755 "$srcdir/bin/superfetch" "$pkgdir/usr/bin/superfetch" # системная сводка: окно открывает лаунчер (magicos-superfetch.desktop)
	# Имя системы: пакет владеет /etc/os-release (на Arch этот путь ничей — pacman заменит им ссылку на Arch).
	# Копия в /usr/share/magicos — источник для magicos.install, который перезаписывает /usr/lib/os-release
	# (этот путь принадлежит пакету filesystem, файл туда положить нельзя — pacman бы запретил установку).
	install -Dm644 dist/os-release/os-release "$pkgdir/etc/os-release"
	install -Dm644 dist/os-release/os-release "$pkgdir/usr/share/magicos/os-release"
	# Помощник superfetch: читает планки памяти (SMBIOS), запускается только
	# через pkexec по правилу org.magicos.superfetch.memory.
	install -Dm755 "$srcdir/bin/superfetch-helper" "$pkgdir/usr/lib/magicos/superfetch-helper"
	install -Dm644 dist/polkit-1/actions/org.magicos.superfetch.policy \
		"$pkgdir/usr/share/polkit-1/actions/org.magicos.superfetch.policy"

	# screenspy: скриншоты, запись и мгновенный повтор. Повтор и запись — службы пользователя magicos-replay@ и
	# magicos-record@ (ниже, со всеми), клавиши — в правилах sway. Скрипт после сохранения вызывает gpu-screen-recorder.
	# Автоочистка (старые файлы screenspy — в корзину) включена пакетом: ссылка в timers.target.wants, как у geoip;
	# дни и выключение — в окне screenspy.
	install -Dm755 "$srcdir/bin/screenspy" "$pkgdir/usr/bin/screenspy"
	install -Dm755 dist/screenspy/screenspy-saved "$pkgdir/usr/lib/magicos/screenspy-saved"
	install -d "$pkgdir/usr/lib/systemd/user/timers.target.wants"
	ln -s ../magicos-screenspy-clean.timer \
		"$pkgdir/usr/lib/systemd/user/timers.target.wants/magicos-screenspy-clean.timer"

	# Экран входа на tty1: greetd (свои настройки — через дополнение службы), в нём cage и kitty с greeter. После входа —
	# sway (с --unsupported-gpu, если загружен драйвер NVIDIA). Службу greetd включает magicos.install.
	install -Dm755 "$srcdir/bin/greeter" "$pkgdir/usr/lib/magicos/greeter"
	install -Dm755 dist/greeter/greeter-session "$pkgdir/usr/lib/magicos/greeter-session"
	install -Dm755 dist/greeter/sway-session "$pkgdir/usr/lib/magicos/sway-session"
	install -Dm644 dist/greeter/greetd.toml "$pkgdir/usr/share/magicos/greetd.toml"
	install -Dm644 dist/greeter/kitty.conf "$pkgdir/usr/share/magicos/greeter/kitty.conf"
	install -Dm644 dist/systemd/system/greetd.service.d/magicos.conf \
		"$pkgdir/usr/lib/systemd/system/greetd.service.d/magicos.conf"

	# Графический слой: конфиг quickshell (служба magicos-shell и правило sway — ниже, со всеми).
	install -Dm644 -t "$pkgdir/etc/xdg/quickshell/magicos" dist/quickshell/magicos/*.qml
	install -Dm644 dist/pam.d/magicos-guard "$pkgdir/etc/pam.d/magicos-guard" # пароль для neugier-guard

	# kitty: сочетания, которые kitty перестаёт перехватывать и отдаёт утилитам (ctrl+shift+z — Lagezentrum).
	install -Dm644 dist/kitty/kitty.conf "$pkgdir/etc/xdg/kitty/kitty.conf"
	# Компактный терминал: настройки kitten quick-access-terminal по умолчанию (клавиши win+shift+enter и win+enter — в правилах sway ниже).
	install -Dm644 dist/kitty/quick-access-terminal.conf "$pkgdir/etc/xdg/kitty/quick-access-terminal.conf"

	# Лаунчер (win+d). Служба magicos-launch (держит окно скрытым) и правило sway — ниже, со всеми.
	install -Dm755 "$srcdir/bin/launch" "$pkgdir/usr/bin/launch"
	# История буфера обмена (win+v): службы magicos-clipboard (запись, cliphist) и magicos-clip (окно меню) и правило sway — ниже, со всеми.
	install -Dm755 "$srcdir/bin/clip" "$pkgdir/usr/bin/clip"
	# Полноэкранные утилиты MagicOS (map, clock, powermenu, wifi, volume, superfetch, lagezentrum) — обычные .desktop-файлы: их видят лаунчер и другие меню.
	install -Dm644 -t "$pkgdir/usr/share/applications" dist/applications/*.desktop

	# Помощник wifi: читает пароль из /var/lib/iwd, запускается только
	# через pkexec по правилу org.magicos.wifi.show-password.
	install -Dm755 "$srcdir/bin/wifi-pass" "$pkgdir/usr/lib/magicos/wifi-pass"
	install -Dm644 dist/polkit-1/actions/org.magicos.wifi.policy \
		"$pkgdir/usr/share/polkit-1/actions/org.magicos.wifi.policy"

	# VPN во вкладке wifi: помощник для /etc/wireguard (через pkexec),
	# килл-свич для wg-quick, правила polkit: список — без пароля,
	# добавить и удалить — с паролем, включить и выключить wg-quick@ —
	# без пароля для wheel.
	install -Dm755 "$srcdir/bin/vpn-conf" "$pkgdir/usr/lib/magicos/vpn-conf"
	install -Dm755 dist/vpn/vpn-killswitch "$pkgdir/usr/lib/magicos/vpn-killswitch"
	install -Dm644 dist/polkit-1/actions/org.magicos.vpn.policy \
		"$pkgdir/usr/share/polkit-1/actions/org.magicos.vpn.policy"
	install -Dm644 dist/polkit-1/rules.d/50-magicos-vpn.rules \
		"$pkgdir/usr/share/polkit-1/rules.d/50-magicos-vpn.rules"

	# Wi-Fi ведёт iwd, NetworkManager — всё остальное.
	install -Dm644 dist/iwd/main.conf "$pkgdir/etc/iwd/main.conf"
	install -Dm644 dist/NetworkManager/conf.d/50-magicos-wifi.conf \
		"$pkgdir/usr/lib/NetworkManager/conf.d/50-magicos-wifi.conf"

	# clock и окна powermenu, wifi, volume и superfetch, повтор и запись screenspy: службы пользователя, D-Bus, клавиши и правила sway.
	install -Dm644 -t "$pkgdir/usr/lib/systemd/user" dist/systemd/user/*.service dist/systemd/user/*.target dist/systemd/user/*.timer
	install -Dm644 -t "$pkgdir/usr/share/dbus-1/services" dist/dbus-1/services/*.service
	install -Dm644 -t "$pkgdir/etc/sway/config.d" dist/sway/config.d/*.conf

	# powermenu: сама утилита, помощник автосна (через pkexec) и службы-сторожа, правила
	# polkit: автосон и отмена отложенного действия — без пароля для wheel.
	install -Dm755 "$srcdir/bin/powermenu" "$pkgdir/usr/bin/powermenu"
	install -Dm755 "$srcdir/bin/power-conf" "$pkgdir/usr/lib/magicos/power-conf"
	install -Dm644 dist/polkit-1/actions/org.magicos.power.policy \
		"$pkgdir/usr/share/polkit-1/actions/org.magicos.power.policy"
	install -Dm644 dist/polkit-1/rules.d/50-magicos-power.rules \
		"$pkgdir/usr/share/polkit-1/rules.d/50-magicos-power.rules"
	install -Dm644 -t "$pkgdir/usr/lib/systemd/system" \
		dist/systemd/system/magicos-autosleep.service dist/systemd/system/magicos-autosleep-once.service

	# arkancrypt: перед сном и выключением logind ждёт, пока архив закроется, до 15 секунд, а не 5.
	install -Dm644 dist/systemd/logind.conf.d/50-magicos.conf \
		"$pkgdir/usr/lib/systemd/logind.conf.d/50-magicos.conf"

	# База стран для карты vpn в wifi: обновлялка от своего пользователя
	# пишет /var/lib/magicos-geoip. Таймер включён пакетом (ссылка в
	# timers.target.wants, как у man-db), а запускает его при установке хук
	# pacman — после того как хуки systemd создали пользователя и перечитали
	# службы.
	install -Dm755 "$srcdir/bin/geoip-update" "$pkgdir/usr/lib/magicos/geoip-update"
	install -Dm644 dist/geoip/magicos-geoip.sysusers "$pkgdir/usr/lib/sysusers.d/magicos-geoip.conf"
	install -Dm644 -t "$pkgdir/usr/lib/systemd/system" \
		dist/geoip/magicos-geoip-update.service dist/geoip/magicos-geoip-update.timer
	install -d "$pkgdir/usr/lib/systemd/system/timers.target.wants"
	ln -s ../magicos-geoip-update.timer \
		"$pkgdir/usr/lib/systemd/system/timers.target.wants/magicos-geoip-update.timer"
	install -Dm644 dist/geoip/90-magicos-geoip.hook "$pkgdir/usr/share/libalpm/hooks/90-magicos-geoip.hook"
}
