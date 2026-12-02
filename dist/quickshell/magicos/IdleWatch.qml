// IdleWatch — монитор простоя, который подхватывает новый timeout.
// IdleMonitor в quickshell берёт timeout только при создании, а настройки
// intrusive приходят уже после запуска (и меняются на лету) — поэтому
// здесь монитор создаётся заново на каждое новое время. Выключен — простоя
// нет (isIdle — false).
import QtQuick
import Quickshell
import Quickshell.Wayland

Scope {
	id: w

	property bool enabled: true
	property real timeout: 60 // секунд
	property bool respectInhibitors: true // видео не даёт гаснуть экрану — не простой
	property bool isIdle: false

	onEnabledChanged: if (!enabled) isIdle = false
	onTimeoutChanged: isIdle = false

	Variants {
		model: w.enabled ? [w.timeout] : []

		IdleMonitor {
			required property var modelData
			timeout: modelData
			respectInhibitors: w.respectInhibitors
			onIsIdleChanged: w.isIdle = isIdle
		}
	}
}
