package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Килл-свич (dist/vpn/vpn-killswitch) — с заглушками iptables, ip6tables
// и wg: они записывают вызовы, а iptables падает на вызове, где есть
// FAIL_ON. Удаление правил (-D) у заглушки всегда не удаётся — правил нет.
func killswitch(t *testing.T, failOn, mark string, args ...string) (calls []string, code int) {
	t.Helper()
	bin, log := t.TempDir(), filepath.Join(t.TempDir(), "log")
	stub := `#!/bin/sh
echo "${0##*/} $*" >> "$LOG"
case " $* " in *" -D "*) exit 1 ;; esac
[ -n "$FAIL_ON" ] && case "${0##*/} $*" in *"$FAIL_ON"*) exit 1 ;; esac
exit 0
`
	for _, n := range []string{"iptables", "ip6tables"} {
		os.WriteFile(filepath.Join(bin, n), []byte(stub), 0o755)
	}
	os.WriteFile(filepath.Join(bin, "wg"), []byte("#!/bin/sh\necho "+mark+"\n"), 0o755)
	script, _ := filepath.Abs("../../dist/vpn/vpn-killswitch")
	cmd := exec.Command("/bin/sh", append([]string{script}, args...)...)
	cmd.Env = []string{"PATH=" + bin + ":/usr/bin:/bin", "LOG=" + log, "FAIL_ON=" + failOn}
	err := cmd.Run()
	if ee, ok := err.(*exec.ExitError); ok {
		code = ee.ExitCode()
	} else if err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(log)
	for _, l := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		if l != "" {
			calls = append(calls, l)
		}
	}
	return calls, code
}

func has(calls []string, want string) bool {
	for _, c := range calls {
		if c == want {
			return true
		}
	}
	return false
}

func TestKillSwitchUp(t *testing.T) {
	calls, code := killswitch(t, "", "0xca6c", "up", "nl-124")
	if code != 0 {
		t.Fatalf("exit %d:\n%s", code, strings.Join(calls, "\n"))
	}
	for _, want := range []string{
		"iptables -w -A MAGICOS-O-nl-124 -o nl-124 -j RETURN",
		"iptables -w -A MAGICOS-O-nl-124 -m mark --mark 0xca6c -j RETURN",
		"iptables -w -A MAGICOS-O-nl-124 -o virbr+ -j RETURN",
		"iptables -w -A MAGICOS-O-nl-124 -j REJECT",
		"iptables -w -I OUTPUT 1 -j MAGICOS-O-nl-124",
		"ip6tables -w -A MAGICOS-O-nl-124 -j REJECT",
		"ip6tables -w -I OUTPUT 1 -j MAGICOS-O-nl-124",
		"iptables -w -A MAGICOS-F-nl-124 -i virbr+ ! -o virbr+ -j REJECT",
		"iptables -w -A MAGICOS-F-nl-124 -i nl-124 -m conntrack --ctstate RELATED,ESTABLISHED -j ACCEPT",
		"iptables -w -t nat -A MAGICOS-N-nl-124 -o nl-124 -j MASQUERADE",
	} {
		if !has(calls, want) {
			t.Errorf("no %q", want)
		}
	}
	// REJECT — последним в цепочке: всё разрешённое — до него.
	last := map[string]int{}
	for i, c := range calls {
		if strings.HasPrefix(c, "iptables -w -A MAGICOS-O-") {
			last[c] = i
		}
	}
	rej := last["iptables -w -A MAGICOS-O-nl-124 -j REJECT"]
	for c, i := range last {
		if i > rej {
			t.Errorf("after REJECT: %q", c)
		}
	}
}

// Не удалось поставить защиту — убрать всё и выйти с ошибкой: wg-quick
// тогда туннель не поднимет.
func TestKillSwitchFailsClosed(t *testing.T) {
	calls, code := killswitch(t, "ip6tables -w -t mangle -N", "0xca6c", "up", "wg0")
	if code != 1 {
		t.Fatalf("exit %d", code)
	}
	if !has(calls[len(calls)-1:], "ip6tables -w -t mangle -X MAGICOS-M-wg0") {
		t.Errorf("no cleanup after failure:\n%s", strings.Join(calls, "\n"))
	}
	// Без метки wg-quick (не весь трафик в туннель) — не включаемся.
	if _, code := killswitch(t, "", "off", "up", "wg0"); code != 1 {
		t.Errorf("no fwmark: exit %d", code)
	}
}

// down не падает никогда — иначе wg-quick не опустит туннель.
func TestKillSwitchDown(t *testing.T) {
	calls, code := killswitch(t, "-X", "", "down", "wg0")
	if code != 0 || !has(calls, "iptables -w -t filter -D OUTPUT -j MAGICOS-O-wg0") {
		t.Fatalf("exit %d:\n%s", code, strings.Join(calls, "\n"))
	}
	for _, bad := range [][]string{{"up", "a;b"}, {"up", "a b"}, {"up", ""}, {"up", "abcdefghijklmnop"}, {"sideways", "wg0"}} {
		if calls, code := killswitch(t, "", "0x1", bad...); code != 2 || len(calls) != 0 {
			t.Errorf("%q: exit %d, calls %v", bad, code, calls)
		}
	}
}
