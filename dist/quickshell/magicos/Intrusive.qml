// Настройки помощников intrusive для графического слоя: что выбрано в
// утилите intrusive (~/.config/magicos/intrusive.json) и время сна из
// clock (служба clockd, ~/.local/state/magicos/clock.json). Время отхода
// ко сну одно на двоих: его меняют и в clock, и в intrusive — хранит его
// clockd, а здесь только читается.
pragma Singleton

import QtQuick
import Quickshell
import Quickshell.Io

Singleton {
	id: conf

	property var data: ({})
	readonly property var eyeSaver: data.eyeSaver || ({})
	readonly property var sleepSaver: data.sleepSaver || ({})
	readonly property var neugierGuard: data.neugierGuard || ({})

	// Время сна, минуты от полуночи. Пока clockd его не записал — как
	// DefaultSleep в internal/clock.
	property int bed: 23 * 60
	property int wake: 7 * 60

	FileView {
		path: Quickshell.env("HOME") + "/.config/magicos/intrusive.json"
		watchChanges: true
		printErrors: false // файла нет — настройки по умолчанию
		onFileChanged: reload()
		onLoaded: {
			try {
				conf.data = JSON.parse(text())
			} catch (e) {
				conf.data = ({})
			}
		}
		onLoadFailed: conf.data = ({})
	}

	FileView {
		path: (Quickshell.env("XDG_STATE_HOME") || Quickshell.env("HOME") + "/.local/state") + "/magicos/clock.json"
		watchChanges: true
		printErrors: false
		onFileChanged: reload()
		onLoaded: {
			try {
				const s = JSON.parse(text()).Sleep
				if (s) {
					conf.bed = s.Bed
					conf.wake = s.Wake
				}
			} catch (e) {
			}
		}
	}
}
