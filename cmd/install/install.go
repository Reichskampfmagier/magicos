package main

import (
	"bufio"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"magicos/internal/theme"
)

// Установка: «install?» → Enter. Установщик кладёт файлы archinstall в
// /run/magicos-install (в памяти, только root) и запускает magicos-install
// (archinstall с плагином MagicOS) без его меню. Справа:
//
//	 ◌ installing magicos   4:12
//
//	   Installing packages: base linux-lts …
//	   … последние строки вывода archinstall
//
// Пока идёт установка, клавиши не действуют: прерванная на полпути она
// оставит диск в непонятном состоянии. Файл паролей удаляется, как только
// archinstall закончил. В конце — Enter: перезагрузка; q — в консоль. Не
// вышло — где лог.

// runDir — куда кладутся файлы archinstall; installCmd — чем ставить. Тесты
// подменяют.
var (
	runDir     = "/run/magicos-install"
	installCmd = "magicos-install"
	rebootCmd  = []string{"systemctl", "reboot"}
)

// installLog — лог archinstall: о нём — если не вышло.
const installLog = "/var/log/archinstall/install.log"

// installOK — так archinstall сообщает, что всё получилось.
const installOK = "Installation completed without any errors"

// logLines — сколько последних строк вывода видно.
const logLines = 7

// installRun — идёт или прошла установка.
type installRun struct {
	on    bool      // запущена
	done  bool      // закончилась
	ok    bool      // без ошибок
	start time.Time // когда начали
	end   time.Time
	lines []string // последние строки вывода
	err   string   // почему не вышло
	log   string   // где подробности
	ch    chan tea.Msg
}

// installLineMsg — строка вывода archinstall; installDoneMsg — он закончил.
type (
	installLineMsg string
	installDoneMsg struct {
		ok  bool
		err string
		log string // где подробности
	}
)

// writeRunFiles — файлы archinstall в dir: настройки, пароли, данные для
// плагина. Пути: настройки, пароли, данные.
func (m model) writeRunFiles(dir string) (cfgPath, credsPath, extraPath string, err error) {
	cfg, err := m.installConfig()
	if err != nil {
		return
	}
	creds, err := m.installCreds(false)
	if err != nil {
		return
	}
	extra, err := m.installExtra()
	if err != nil {
		return
	}
	if err = os.MkdirAll(dir, 0o700); err != nil {
		return
	}
	cfgPath, credsPath, extraPath = filepath.Join(dir, "user_configuration.json"), filepath.Join(dir, "user_credentials.json"), filepath.Join(dir, extraName)
	for p, b := range map[string][]byte{cfgPath: cfg, credsPath: creds, extraPath: extra} {
		if err = os.WriteFile(p, append(b, '\n'), 0o600); err != nil {
			return
		}
	}
	return
}

// startInstall — записать файлы, подготовить диск (prep.go: изменение
// размера разделов) и запустить archinstall.
func (m model) startInstall() (model, tea.Cmd) {
	steps, err := m.prepSteps()
	if err != nil {
		m.saveErr = err.Error()
		return m, nil
	}
	cfg, creds, extra, err := m.writeRunFiles(runDir)
	if err != nil {
		os.Remove(creds)
		m.saveErr = err.Error()
		return m, nil
	}
	if _, err := exec.LookPath(installCmd); err != nil {
		os.Remove(creds)
		m.saveErr = err.Error()
		return m, nil
	}
	ch := make(chan tea.Msg, 64)
	go func() { // вывод — строками; конец — ok, если archinstall так и сказал
		r, w := io.Pipe()
		ok := false
		done := make(chan struct{})
		go func() {
			s := bufio.NewScanner(r)
			s.Buffer(make([]byte, 64<<10), 1<<20)
			for s.Scan() {
				line := s.Text()
				ok = ok || strings.Contains(line, installOK)
				ch <- installLineMsg(line)
			}
			close(done)
		}()
		finish := func(msg installDoneMsg) {
			w.Close()
			<-done           // все строки прочитаны: ok — окончательный
			os.Remove(creds) // пароли — с диска сразу
			ch <- msg
		}
		// Подготовка диска — ещё и в свой лог: archinstall её не видит.
		plog, _ := os.Create(filepath.Join(runDir, prepLogName))
		perr := runPrep(steps, multiWriter(w, plog))
		if plog != nil {
			plog.Close()
		}
		if perr != nil {
			finish(installDoneMsg{err: "preparing the disk failed: " + perr.Error(), log: filepath.Join(runDir, prepLogName)})
			return
		}
		cmd := exec.Command(installCmd, "--config", cfg, "--creds", creds, "--silent")
		cmd.Env = append(os.Environ(), "MAGICOS_EXTRA="+extra)
		cmd.Stdout, cmd.Stderr = w, w
		werr := cmd.Run()
		w.Close()
		<-done
		msg := installDoneMsg{ok: werr == nil && ok, log: installLog}
		if !msg.ok {
			msg.err = "installation failed"
			if werr != nil {
				msg.err += ": " + werr.Error()
			}
		}
		finish(msg)
	}()
	m.inst = installRun{on: true, start: time.Now(), ch: ch}
	m.cursor, m.inside, m.ask = itemInstall, false, false
	return m, waitInstall(ch)
}

// waitInstall — следующее сообщение от установки.
func waitInstall(ch chan tea.Msg) tea.Cmd {
	return func() tea.Msg { return <-ch }
}

// installMsg — строка вывода или конец установки.
func (m model) installMsg(msg tea.Msg) (model, tea.Cmd) {
	switch msg := msg.(type) {
	case installLineMsg:
		line := strings.TrimSpace(ansi.Strip(string(msg)))
		if line != "" {
			m.inst.lines = append(m.inst.lines, line)
			if len(m.inst.lines) > logLines {
				m.inst.lines = m.inst.lines[len(m.inst.lines)-logLines:]
			}
		}
		return m, waitInstall(m.inst.ch)
	case installDoneMsg:
		m.inst.done, m.inst.ok, m.inst.err, m.inst.end, m.inst.log = true, msg.ok, msg.err, time.Now(), msg.log
	}
	return m, nil
}

// installKey — клавиша, пока идёт или прошла установка.
func (m model) installKey(k string) (tea.Model, tea.Cmd) {
	if !m.inst.done {
		return m, nil // прерывать нельзя
	}
	switch k {
	case "enter":
		if m.inst.ok {
			return m, tea.Sequence(tea.Raw(m.logo.Forget()+m.lock.Forget()+m.arrows.Forget()+m.diskPics.Forget()+m.monoPics.Forget()),
				tea.ExecProcess(exec.Command(rebootCmd[0], rebootCmd[1:]...), nil))
		}
	case "q", "esc":
		return m.quit()
	}
	return m, nil
}

// elapsed — сколько идёт установка: «4:12».
func (r installRun) elapsed(now time.Time) string {
	end := now
	if r.done {
		end = r.end
	}
	d := end.Sub(r.start).Round(time.Second)
	s := int(d.Seconds())
	return strconv.Itoa(s/60) + ":" + pad2(s%60)
}

func pad2(n int) string {
	if n < 10 {
		return "0" + strconv.Itoa(n)
	}
	return strconv.Itoa(n)
}

// runLines — правая часть у install во время и после установки.
func (m model) runLines(w int) []string {
	st, r := m.st, m.inst
	var head string
	switch {
	case !r.done:
		head = st.Pulse(m.now).Glyph(theme.Progress) + " " + st.Selected.Render("installing magicos")
	case r.ok:
		head = st.Glyph(theme.Active) + " " + st.Selected.Render("magicos is installed")
	default:
		head = st.Glyph(theme.Error) + " " + st.Error.Render("installation failed")
	}
	out := []string{" " + head + "   " + st.Dim.Render(r.elapsed(m.now)), ""}
	for _, l := range r.lines {
		out = append(out, "   "+st.Dim.Render(trunc(l, w-4)))
	}
	switch {
	case r.done && r.ok:
		out = append(out, "", " "+st.Row.Render(trunc("take out the install drive, then reboot", w-2)))
		if note := m.bootNote(); note != "" {
			out = append(out, " "+st.Dim.Render(trunc(note, w-2)))
		}
	case r.done:
		out = append(out, "", " "+st.Error.Render(trunc(theme.GlyphError+" "+r.err, w-2)),
			" "+st.Dim.Render(trunc("log: "+r.log, w-2)))
	}
	return out
}

// runHints — подсказки клавиш во время и после установки.
func (m model) runHints() []theme.KeyHint {
	switch {
	case !m.inst.done:
		return nil // клавиши не действуют
	case m.inst.ok:
		return []theme.KeyHint{{Key: "enter", Do: "reboot"}, {Key: "q", Do: "console"}}
	}
	return []theme.KeyHint{{Key: "q", Do: "quit"}}
}

// prepLogName — лог подготовки диска в runDir.
const prepLogName = "prep.log"

// multiWriter — w и, если есть, файл f.
func multiWriter(w io.Writer, f *os.File) io.Writer {
	if f == nil {
		return w
	}
	return io.MultiWriter(w, f)
}
