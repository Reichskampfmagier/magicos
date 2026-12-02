// Package wg — подключения WireGuard в MagicOS: разбор конфига от
// провайдера, проверка полей и сборка своего конфига для wg-quick.
//
// Из конфига провайдера берутся только данные подключения: ключи,
// адреса, DNS, сервер. Его PostUp, PreDown и прочие команды отбрасываются —
// wg-quick выполняет их от root, а файл скачан из интернета. Свой конфиг
// собирается заново из проверенных полей, и его команды — только
// килл-свич MagicOS (KillSwitch).
package wg

import (
	"bufio"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"regexp"
	"strconv"
	"strings"
)

// Dir — где wg-quick ищет конфиги: /etc/wireguard/<имя>.conf.
const Dir = "/etc/wireguard"

// KillSwitch — килл-свич: wg-quick вызывает его после подъёма туннеля
// и перед его остановкой (dist/vpn/vpn-killswitch).
const KillSwitch = "/usr/lib/magicos/vpn-killswitch"

// Marker — первая строка конфига, собранного MagicOS: по ней утилита
// отличает свои подключения от чужих и чужие не трогает.
const Marker = "# MagicOS VPN"

// MaxFile — самый большой конфиг, который читаем.
const MaxFile = 64 << 10

// DefaultKeepalive — PersistentKeepalive, если провайдер его не задал:
// держит путь через NAT открытым.
const DefaultKeepalive = 25

// Config — подключение: то, что выдал провайдер.
type Config struct {
	Name         string   `json:"name"`          // имя интерфейса и файла
	PrivateKey   string   `json:"private_key"`   // свой ключ
	Address      []string `json:"address"`       // адреса интерфейса с маской
	DNS          []string `json:"dns"`           // серверы DNS внутри туннеля
	MTU          int      `json:"mtu"`           // 0 — подберёт wg-quick
	PublicKey    string   `json:"public_key"`    // ключ сервера
	PresharedKey string   `json:"preshared_key"` // "" — нет
	Endpoint     string   `json:"endpoint"`      // сервер: host:port
	Keepalive    int      `json:"keepalive"`     // PersistentKeepalive, с
}

// Wipe затирает ключи (строки в Go не затереть — только отпустить).
func (c *Config) Wipe() { c.PrivateKey, c.PresharedKey = "", "" }

// FieldError — что не так с полем Field.
type FieldError struct {
	Field  string // name, private key, address, dns, server key, preshared key, endpoint, mtu, keepalive
	Reason string
}

func (e *FieldError) Error() string { return e.Field + ": " + e.Reason }

func fieldErr(field, reason string) error { return &FieldError{field, reason} }

// Имена полей — как в форме утилиты.
const (
	FName      = "name"
	FPrivate   = "private key"
	FAddress   = "address"
	FDNS       = "dns"
	FPublic    = "server key"
	FPreshared = "preshared key"
	FEndpoint  = "endpoint"
	FMTU       = "mtu"
	FKeepalive = "keepalive"
)

// Parse разбирает конфиг wg-quick. Берёт только данные подключения;
// команды (PostUp и т. п.), Table, SaveConfig и неизвестное — пропускает.
// Имя (Name) не заполняет: оно — от имени файла (NameFrom). Без
// PersistentKeepalive — DefaultKeepalive. Полей не
// проверяет — это Validate; ошибка — только если это не конфиг WireGuard.
func Parse(text string) (Config, error) {
	c := Config{Keepalive: DefaultKeepalive} // не задан — как по умолчанию; «off» — выключен
	section, peers := "", 0
	hasIface := false
	sc := bufio.NewScanner(strings.NewReader(text))
	sc.Buffer(make([]byte, 0, 4096), MaxFile)
	for sc.Scan() {
		l := strings.TrimSpace(sc.Text())
		if i := strings.IndexByte(l, '#'); i >= 0 {
			l = strings.TrimSpace(l[:i])
		}
		if l == "" {
			continue
		}
		if strings.HasPrefix(l, "[") && strings.HasSuffix(l, "]") {
			section = strings.ToLower(strings.TrimSpace(l[1 : len(l)-1]))
			switch section {
			case "interface":
				hasIface = true
			case "peer":
				peers++
			}
			continue
		}
		k, v, ok := strings.Cut(l, "=")
		if !ok {
			continue
		}
		k, v = strings.ToLower(strings.TrimSpace(k)), strings.TrimSpace(v)
		switch section + "." + k {
		case "interface.privatekey":
			c.PrivateKey = v
		case "interface.address":
			c.Address = append(c.Address, list(v)...)
		case "interface.dns":
			for _, d := range list(v) {
				if _, err := netip.ParseAddr(d); err == nil {
					c.DNS = append(c.DNS, d) // домены поиска пропускаем
				}
			}
		case "interface.mtu":
			c.MTU, _ = strconv.Atoi(v)
		case "peer.publickey":
			c.PublicKey = v
		case "peer.presharedkey":
			c.PresharedKey = v
		case "peer.endpoint":
			c.Endpoint = v
		case "peer.persistentkeepalive":
			if v == "off" {
				c.Keepalive = 0
			} else {
				c.Keepalive, _ = strconv.Atoi(v)
			}
		}
	}
	if err := sc.Err(); err != nil {
		return Config{}, err
	}
	switch {
	case !hasIface || peers == 0:
		return Config{}, errors.New("not a WireGuard config")
	case peers > 1:
		return Config{}, errors.New("several servers in one config are not supported")
	}
	return c, nil
}

// list — значения через запятую.
func list(v string) []string {
	var out []string
	for _, s := range strings.Split(v, ",") {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	return out
}

// nameRe — имя интерфейса, как его принимает wg-quick, но без «=» и «+»:
// systemd пишет их в имени службы кодами, и имя стало бы нечитаемым.
var nameRe = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,14}$`)

// CheckName — годится ли имя подключения.
func CheckName(s string) error {
	switch {
	case s == "":
		return fieldErr(FName, "required")
	case len(s) > 15:
		return fieldErr(FName, "up to 15 characters")
	case !nameRe.MatchString(s):
		return fieldErr(FName, "only letters, digits, - _ .")
	}
	return nil
}

// NameFrom — имя подключения из имени файла: без .conf, лишние знаки —
// «-», не длиннее 15.
func NameFrom(file string) string {
	file = strings.TrimSuffix(file[strings.LastIndexByte(file, '/')+1:], ".conf")
	var b strings.Builder
	dash := false
	for _, r := range file {
		ok := r < 128 && (r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '.')
		switch {
		case ok:
			b.WriteRune(r)
			dash = false
		case !dash && b.Len() > 0:
			b.WriteByte('-')
			dash = true
		}
	}
	s := strings.Trim(b.String(), "-.")
	if len(s) > 15 {
		s = strings.TrimRight(s[:15], "-.")
	}
	return s
}

// CheckKey — ключ WireGuard: 32 байта в base64.
func CheckKey(field, s string) error {
	if s == "" {
		return fieldErr(field, "required")
	}
	b, err := base64.StdEncoding.DecodeString(s)
	if err != nil || len(b) != 32 {
		return fieldErr(field, "not a WireGuard key")
	}
	return nil
}

// ParseAddresses — адреса интерфейса через запятую; без маски — /32 или /128.
func ParseAddresses(s string) ([]string, error) {
	var out []string
	for _, a := range list(s) {
		if p, err := netip.ParsePrefix(a); err == nil {
			out = append(out, p.String())
			continue
		}
		ip, err := netip.ParseAddr(a)
		if err != nil {
			return nil, fieldErr(FAddress, "not an address: "+a)
		}
		out = append(out, netip.PrefixFrom(ip, ip.BitLen()).String())
	}
	if len(out) == 0 {
		return nil, fieldErr(FAddress, "required")
	}
	return out, nil
}

// ParseDNS — серверы DNS через запятую. Нужен хотя бы один: с килл-свичем
// DNS из локальной сети недоступен, и без своего DNS имена не найдутся.
func ParseDNS(s string) ([]string, error) {
	var out []string
	for _, d := range list(s) {
		ip, err := netip.ParseAddr(d)
		if err != nil {
			return nil, fieldErr(FDNS, "not an address: "+d)
		}
		out = append(out, ip.String())
	}
	if len(out) == 0 {
		return nil, fieldErr(FDNS, "required")
	}
	return out, nil
}

var hostRe = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?(\.[A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?)*$`)

// CheckEndpoint — сервер: host:port (IPv6 — в скобках).
func CheckEndpoint(s string) error {
	if s == "" {
		return fieldErr(FEndpoint, "required")
	}
	host, port, err := net.SplitHostPort(s)
	if err != nil {
		return fieldErr(FEndpoint, "host:port")
	}
	if p, err := strconv.Atoi(port); err != nil || p < 1 || p > 65535 {
		return fieldErr(FEndpoint, "bad port")
	}
	if _, err := netip.ParseAddr(host); err == nil {
		return nil
	}
	if len(host) > 253 || !hostRe.MatchString(host) {
		return fieldErr(FEndpoint, "bad host")
	}
	return nil
}

// Validate проверяет всё подключение; первая ошибка — *FieldError.
// Адреса и DNS приводит к единому виду.
func (c *Config) Validate() error {
	if err := CheckName(c.Name); err != nil {
		return err
	}
	if err := CheckKey(FPrivate, c.PrivateKey); err != nil {
		return err
	}
	a, err := ParseAddresses(strings.Join(c.Address, ","))
	if err != nil {
		return err
	}
	d, err := ParseDNS(strings.Join(c.DNS, ","))
	if err != nil {
		return err
	}
	c.Address, c.DNS = a, d
	if err := CheckKey(FPublic, c.PublicKey); err != nil {
		return err
	}
	if c.PresharedKey != "" {
		if err := CheckKey(FPreshared, c.PresharedKey); err != nil {
			return err
		}
	}
	if err := CheckEndpoint(c.Endpoint); err != nil {
		return err
	}
	if c.MTU != 0 && (c.MTU < 1280 || c.MTU > 9000) {
		return fieldErr(FMTU, "1280–9000")
	}
	if c.Keepalive < 0 || c.Keepalive > 65535 {
		return fieldErr(FKeepalive, "0–65535")
	}
	return nil
}

// Render собирает конфиг MagicOS. Весь трафик — через туннель
// (AllowedIPs = 0.0.0.0/0, ::/0): на этом стоит килл-свич.
func Render(c Config) (string, error) {
	if err := c.Validate(); err != nil {
		return "", err
	}
	var b strings.Builder
	p := func(format string, a ...any) { fmt.Fprintf(&b, format+"\n", a...) }
	p("%s — written by wifi, kill switch: %s", Marker, KillSwitch)
	p("[Interface]")
	p("PrivateKey = %s", c.PrivateKey)
	p("Address = %s", strings.Join(c.Address, ", "))
	p("DNS = %s", strings.Join(c.DNS, ", "))
	if c.MTU != 0 {
		p("MTU = %d", c.MTU)
	}
	p("PostUp = %s up %%i", KillSwitch)
	p("PreDown = %s down %%i", KillSwitch)
	p("")
	p("[Peer]")
	p("PublicKey = %s", c.PublicKey)
	if c.PresharedKey != "" {
		p("PresharedKey = %s", c.PresharedKey)
	}
	p("AllowedIPs = 0.0.0.0/0, ::/0")
	p("Endpoint = %s", c.Endpoint)
	if c.Keepalive > 0 {
		p("PersistentKeepalive = %d", c.Keepalive)
	}
	return b.String(), nil
}

// Ours — собран ли конфиг MagicOS (по первой строке).
func Ours(text string) bool { return strings.HasPrefix(text, Marker) }

// Unit — служба systemd, которая держит подключение: wg-quick@<имя>.
// Имя — как есть, без экранирования systemd-escape: служба передаёт его
// wg-quick через %i, не раскодируя. Все знаки, которые пропускает
// CheckName, в имени службы допустимы.
func Unit(name string) string { return "wg-quick@" + name + ".service" }
