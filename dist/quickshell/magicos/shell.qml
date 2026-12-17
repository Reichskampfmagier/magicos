// Графический слой MagicOS на quickshell: один процесс на весь сеанс
// (служба magicos-shell): круговое меню раскладок и помощники intrusive —
// перерывы eye-saver (рамка и блокировка экрана), sleep-saver (рамка,
// ужелтение экрана, принудительное меню выключения) и охрана neugier-guard;
// закрытие окон щелчком (ctrl+win+q); состояние архива arkancrypt (win+a).
//
// Файлы конфига не отслеживаются: иначе quickshell перечитывает их прямо
// посреди обновления пакета, пока pacman подменяет файлы, и падает на
// недописанном («EyeSaver is not a type»). Новая версия берётся после
// systemctl --user restart magicos-shell (об этом пишет установщик).
import Quickshell
import Quickshell.Io

ShellRoot {
	settings.watchFiles: false

	LayoutMenu {}
	KillMode {}
	ArkanStatus {}
	EyeSaver { id: eye; guarded: guard.armed }
	SleepSaver { guarded: guard.armed }
	NeugierGuard { id: guard }

	// win+q — общая клавиша intrusive: охрана взведена — авторизация,
	// иначе перерыв eye-saver.
	IpcHandler {
		target: "intrusive"
		function winq(): void {
			console.info("win+q")
			if (!guard.auth())
				eye.lock()
		}
		function arm(): void {
			console.info("win+alt+q")
			guard.armNow()
		}
	}
}
