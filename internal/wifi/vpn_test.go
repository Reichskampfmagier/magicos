package wifi

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
)

// Ключи для тестов — не настоящие.
const (
	testKeyA = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="
	testKeyB = "BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBA="
)

// feed выполняет команду (и пачки команд) и отдаёт модели сообщения
// вкладки vpn. Таймеры не ждём.
func feed(m model, cmd tea.Cmd) model {
	if cmd == nil {
		return m
	}
	done := make(chan tea.Msg, 1)
	go func() { done <- cmd() }()
	select {
	case msg := <-done:
		switch msg := msg.(type) {
		case tea.BatchMsg:
			for _, c := range msg {
				m = feed(m, c)
			}
		case vpnListMsg, vpnStatesMsg, vpnOpMsg, vpnAddedMsg:
			mm, next := m.Update(msg)
			m = feed(mm.(model), next)
		}
	case <-time.After(50 * time.Millisecond):
	}
	return m
}

func vpnFake() *fake {
	return &fake{
		vpns:     []vpnConf{{"nl", "198.51.100.7:51820"}, {"us", "203.0.113.9:51820"}},
		vpnState: map[string]string{"nl": "active", "us": "inactive"},
	}
}

// vpnTab — модель на вкладке vpn, курсор на подключении name.
func vpnTab(t *testing.T, f *fake, name string) model {
	t.Helper()
	m := loaded(f, around())
	m = feed(m, m.vpnLoad())
	m, _ = press(m, tea.KeyLeft) // по кругу: available ← vpn
	if m.tab != tabVPN {
		t.Fatal("no vpn tab")
	}
	for i := 0; i < 5; i++ {
		if r, ok := m.vpnAt(); ok && r.name == name {
			return m
		}
		m, _ = key(m, 'j')
	}
	t.Fatalf("no vpn row %q", name)
	return m
}

func screenText(m model) string { return strings.Join(frame(m), "\n") }

func TestVPNRows(t *testing.T) {
	m := vpnTab(t, vpnFake(), "nl")
	text := screenText(m)
	for _, want := range []string{"─ vpn ─", " nl  ● on", "198.51.100.7:51820", " us  ○ off", "enter turn off · x delete · a add"} {
		if !strings.Contains(text, want) {
			t.Errorf("no %q:\n%s", want, text)
		}
	}
}

// Включённым может быть только одно: включаем us — nl выключается.
func TestVPNSwitch(t *testing.T) {
	f := vpnFake()
	m := vpnTab(t, f, "us")
	m, cmd := key(m, '\r')
	if !strings.Contains(screenText(m), "us  ○ connecting…") {
		t.Errorf("no progress:\n%s", screenText(m))
	}
	// Пока идёт одно действие, другое не начинается.
	m, _ = key(m, 'k')
	if m2, cmd2 := key(m, '\r'); len(m2.vpn.op) != 1 {
		t.Error("second action started")
	} else {
		feed(m2, cmd2)
	}
	m = feed(m, cmd)
	if strings.Join(f.vpnCalls, ";") != "start us [nl]" {
		t.Fatalf("calls: %v", f.vpnCalls)
	}
	if len(m.vpn.op) != 0 {
		t.Error("action is still running")
	}
	// Включённое (теперь us: nl выключилось) — Enter выключает.
	m = vpnTab(t, f, "us")
	m, cmd = key(m, '\r')
	feed(m, cmd)
	if f.vpnCalls[len(f.vpnCalls)-1] != "stop us" {
		t.Fatalf("calls: %v", f.vpnCalls)
	}
}

// Удаление: X ставит вопрос, X ещё раз ничего не меняет, Esc снимает,
// Enter подтверждает.
func TestVPNDelete(t *testing.T) {
	f := vpnFake()
	m := vpnTab(t, f, "us")
	m, _ = key(m, 'x')
	m, _ = key(m, 'x')
	if !strings.Contains(screenText(m), "delete?") || len(f.vpnCalls) != 0 {
		t.Fatalf("ask:\n%s\n%v", screenText(m), f.vpnCalls)
	}
	m, _ = press(m, tea.KeyEscape)
	if m.vpn.ask != "" || m.quit {
		t.Fatal("esc must only drop the question")
	}
	m, _ = key(m, 'ч') // x в русской раскладке
	m, cmd := key(m, '\r')
	m = feed(m, cmd)
	if strings.Join(f.vpnCalls, ";") != "delete us" {
		t.Fatalf("calls: %v", f.vpnCalls)
	}
}

const providerConf = `[Interface]
PrivateKey = ` + testKeyA + `
Address = 10.2.0.2/32
DNS = 10.2.0.1
PostUp = iptables -F

[Peer]
PublicKey = ` + testKeyB + `
AllowedIPs = 0.0.0.0/0, ::/0
Endpoint = 198.51.100.7:51820
`

// Конфиг из загрузок: форма заполнена, ключ скрыт, Enter — сохранить.
func TestVPNAddFromDownloads(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "NL-FREE#124.conf"), []byte(providerConf), 0o600)
	os.WriteFile(filepath.Join(dir, "notes.conf"), []byte("not wireguard"), 0o600)
	old := downloadsDir
	downloadsDir = func() string { return dir }
	defer func() { downloadsDir = old }()

	f := vpnFake()
	m := vpnTab(t, f, "nl")
	m, _ = key(m, 'a')
	text := screenText(m)
	if !strings.Contains(text, "NL-FREE#124.conf") || strings.Contains(text, "notes.conf") ||
		!strings.Contains(text, "path…") || !strings.Contains(text, "manually…") {
		t.Fatalf("pick:\n%s", text)
	}
	m, _ = key(m, '\r')
	text = screenText(m)
	if !strings.Contains(text, "NL-FREE-124") || strings.Contains(text, testKeyA) || !strings.Contains(text, testKeyB) {
		t.Fatalf("form:\n%s", text)
	}
	m, cmd := key(m, '\r')
	if !strings.Contains(screenText(m), "saving…") {
		t.Errorf("no saving:\n%s", screenText(m))
	}
	m = feed(m, cmd)
	if len(f.added) != 1 {
		t.Fatalf("calls: %v", f.vpnCalls)
	}
	c := f.added[0]
	if c.Name != "NL-FREE-124" || c.PrivateKey != testKeyA || c.Endpoint != "198.51.100.7:51820" || c.DNS[0] != "10.2.0.1" || c.Keepalive != 25 {
		t.Errorf("config: %+v", c)
	}
	if m.vpn.add != nil {
		t.Error("form is still open")
	}
}

// Вручную: Enter ведёт к незаполненному полю, ошибка — у поля, буквы —
// просто буквы, вставка работает.
func TestVPNAddManual(t *testing.T) {
	old := downloadsDir
	downloadsDir = func() string { return t.TempDir() }
	defer func() { downloadsDir = old }()

	f := vpnFake()
	m := vpnTab(t, f, "nl")
	m, _ = key(m, 'a')
	m, _ = key(m, 'm')
	if m.vpn.add == nil || m.vpn.add.stage != addForm {
		t.Fatal("no form")
	}
	if !strings.Contains(screenText(m), "PrivateKey from [Interface]") {
		t.Errorf("empty fields must say what to type:\n%s", screenText(m))
	}
	m, _ = key(m, '\r')
	if m.vpn.add.errs[iName] != "required" {
		t.Errorf("enter on empty name: %q", m.vpn.add.errs[iName])
	}
	m = typeText(m, "nl")
	m, _ = key(m, '\r')
	if m.vpn.add.errs[iName] != "already exists" {
		t.Errorf("name taken: %q", m.vpn.add.errs[iName])
	}
	m, _ = key(m, '\b')
	m, _ = press(m, tea.KeyBackspace)
	m, _ = press(m, tea.KeyBackspace)
	m = typeText(m, "qx")
	if m.quit || m.vpn.ask != "" {
		t.Fatal("letters acted as keys")
	}
	m, _ = key(m, '\r') // имя верное — к первому пустому полю, без ошибки
	if a := m.vpn.add; a.cur != iPrivate || a.errs[iPrivate] != "" {
		t.Fatalf("cur %d, err %q", a.cur, a.errs[iPrivate])
	}
	paste := func(s string) {
		mm, _ := m.Update(tea.PasteMsg{Content: s})
		m = mm.(model)
	}
	paste(" " + testKeyA + "\n")
	m, _ = press(m, tea.KeyDown)
	paste("10.2.0.2/32")
	m, _ = press(m, tea.KeyDown)
	paste("10.2.0.1")
	m, _ = press(m, tea.KeyDown)
	paste("not a key")
	m, _ = key(m, '\r')
	if m.vpn.add.errs[iPublic] != "not a WireGuard key" {
		t.Fatalf("bad key: %q", m.vpn.add.errs[iPublic])
	}
	m, _ = press(m, tea.KeyEscape) // назад к списку — всё затёрто
	if m.vpn.add.stage != addPick || len(m.vpn.add.fields[iPrivate]) != 0 {
		t.Fatal("esc must go back and wipe")
	}
	m, _ = press(m, tea.KeyEscape)
	if m.vpn.add != nil || m.quit {
		t.Fatal("esc must close")
	}
}

// Пароль системы для сохранения — поле под формой; Esc — отказ polkit.
func TestVPNAddAuth(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "home.conf"), []byte(providerConf), 0o600)
	old := downloadsDir
	downloadsDir = func() string { return dir }
	defer func() { downloadsDir = old }()

	m := vpnTab(t, vpnFake(), "nl")
	m, _ = key(m, 'a')
	m, _ = key(m, '\r')
	m, _ = key(m, '\r') // сохраняем; команду не выполняем — ждём пароль
	req := authRequest{User: "me", Reply: make(chan []byte, 1), Result: make(chan error, 1)}
	mm, _ := m.Update(authRequestMsg{req})
	m = mm.(model)
	if m.vpn.auth == nil || !strings.Contains(screenText(m), "password for me") {
		t.Fatalf("no auth field:\n%s", screenText(m))
	}
	m = typeText(m, "secret")
	if strings.Contains(screenText(m), "secret") {
		t.Fatal("system password is visible")
	}
	m, _ = press(m, tea.KeyEscape)
	select {
	case p := <-req.Reply:
		if p != nil {
			t.Fatal("password sent on esc")
		}
	case <-time.After(time.Second):
		t.Fatal("polkit got no answer")
	}
	if m.vpn.auth != nil {
		t.Fatal("auth field stayed")
	}
}

// Ключ в файле скрыт звёздочками: поле пустое, курсор — на нём, сказано,
// что делать; вставка заменяет поле целиком, и конфиг сохраняется.
func TestVPNAddMaskedKey(t *testing.T) {
	dir := t.TempDir()
	conf := strings.Replace(providerConf, "PrivateKey = "+testKeyA, "PrivateKey = *****", 1)
	os.WriteFile(filepath.Join(dir, "wg-NL-FREE-124.conf"), []byte(conf), 0o600)
	old := downloadsDir
	downloadsDir = func() string { return dir }
	defer func() { downloadsDir = old }()

	f := vpnFake()
	m := vpnTab(t, f, "nl")
	m, _ = key(m, 'a')
	m, _ = key(m, '\r')
	a := m.vpn.add
	if a.cur != iPrivate || len(a.fields[iPrivate]) != 0 || !strings.Contains(screenText(m), "not in the file · paste it") {
		t.Fatalf("cur %d:\n%s", a.cur, screenText(m))
	}
	mm, _ := m.Update(tea.PasteMsg{Content: testKeyA})
	m = mm.(model)
	mm, _ = m.Update(tea.PasteMsg{Content: testKeyA}) // второй раз — не дописывает
	m = mm.(model)
	m, cmd := key(m, '\r')
	feed(m, cmd)
	if len(f.added) != 1 || f.added[0].PrivateKey != testKeyA || f.added[0].Name != "wg-NL-FREE-124" {
		t.Fatalf("calls %v", f.vpnCalls)
	}
}

// Верхний блок: строка vpn — какое подключение используется.
func TestVPNTopRow(t *testing.T) {
	f := vpnFake()
	m := vpnTab(t, f, "us")
	if !strings.Contains(screenText(m), "vpn:         ● nl  198.51.100.7:51820") {
		t.Errorf("active:\n%s", screenText(m))
	}
	m, _ = key(m, '\r') // включаем us — пока идёт, в строке он
	if !strings.Contains(screenText(m), "vpn:         ○ us · connecting…") {
		t.Errorf("switching:\n%s", screenText(m))
	}
	f.vpnState = map[string]string{"nl": "inactive", "us": "inactive"}
	m = vpnTab(t, f, "us")
	if !strings.Contains(screenText(m), "vpn:         ○ off") {
		t.Errorf("none:\n%s", screenText(m))
	}
}

// Автозапуск виден в строке: boot — поднимется при загрузке.
func TestVPNBootMark(t *testing.T) {
	f := vpnFake()
	f.vpnBoot = map[string]bool{"nl": true}
	m := vpnTab(t, f, "nl")
	text := screenText(m)
	if !strings.Contains(text, "● on              boot  198.51.100.7:51820") ||
		!strings.Contains(text, "○ off                   203.0.113.9:51820") {
		t.Errorf("boot mark:\n%s", text)
	}
}

// Действие кончилось — пометка «connecting…» и новое состояние меняются
// разом: подключение из строки vpn не пропадает ни на миг (иначе карта
// перескакивает на «без VPN» и раскрывается дважды).
func TestVPNNoGapAfterOp(t *testing.T) {
	f := vpnFake()
	f.vpnState["nl"] = "inactive"
	m := vpnTab(t, f, "us")
	m, cmd := key(m, '\r')
	if r, ok := m.vpn.current(); !ok || r.name != "us" {
		t.Fatalf("while connecting: %+v %t", r, ok)
	}
	msg := cmd() // само включение, без перечитывания состояний после него
	mm, _ := m.Update(msg)
	m = mm.(model)
	if r, ok := m.vpn.current(); !ok || r.name != "us" || r.state != "active" {
		t.Errorf("right after the start: %+v %t", r, ok)
	}
}
