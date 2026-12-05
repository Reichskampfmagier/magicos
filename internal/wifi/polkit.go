package wifi

import (
	"bytes"
	"os"
	"os/exec"

	"magicos/internal/polkit"
)

// Пароль системы — внутри интерфейса, через общего агента polkit
// (internal/polkit): поле под строкой сети или под формой VPN.

const (
	showAction      = "org.magicos.wifi.show-password"
	vpnAddAction    = "org.magicos.vpn.add"
	vpnDeleteAction = "org.magicos.vpn.delete"
)

// authRequest — polkitd просит пароль системы.
type authRequest = polkit.Request

// readSecret — пароль сети от помощника wifi-pass через pkexec; пароль
// системы pkexec спросит у нашего агента. Вывод помощника — в память, через
// канал; аргумент у помощника — только имя сети.
func (w *watcher) readSecret(name string) ([]byte, error) {
	if _, err := os.Stat(helperPath); err != nil {
		return nil, errNoHelper
	}
	var pass []byte
	err := w.polkit.With(func() error {
		out := &bytes.Buffer{}
		c := exec.Command("pkexec", "--disable-internal-agent", helperPath, name)
		c.Stdout = out
		err := c.Run()
		pass = bytes.Clone(out.Bytes())
		b := out.Bytes()
		for i := range b {
			b[i] = 0
		}
		return helperErr(err)
	})
	return pass, err
}

// nextAuth ждёт следующий запрос пароля системы.
func (w *watcher) nextAuth() authRequest { return w.polkit.Next() }
