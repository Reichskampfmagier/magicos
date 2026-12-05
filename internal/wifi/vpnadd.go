package wifi

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode"

	tea "charm.land/bubbletea/v2"

	"magicos/internal/theme"
	"magicos/internal/wg"
)

// Добавление подключения VPN (A на вкладке vpn). Провайдер выдаёт готовый
// конфиг WireGuard; из него берутся только данные подключения, а конфиг
// MagicOS с килл-свичем собирает помощник (internal/wg, cmd/vpn-conf).
//
//  1. Выбор: конфиги из папки загрузок (новые сверху), ниже — «path…»
//     (ввести путь самому) и «manually…» (ввести всё руками).
//  2. Форма: имя и данные подключения, по полю на строку; пустое поле
//     подсказывает, что в него вписать. Из файла — уже заполнена, имя —
//     от имени файла. Ключи скрыты (•).
//  3. Enter — проверить: поле с ошибкой показывает её, незаполненное —
//     курсор переходит туда; всё верно — сохранить (пароль системы —
//     в поле под формой).
//
// Буквы в полях — просто буквы; вставка из буфера работает (ключи
// обычно вставляют).

type addStage int

const (
	addPick addStage = iota // список: найденные конфиги, путь, вручную
	addPath                 // поле пути к конфигу
	addForm                 // поля подключения
)

// Поля формы — по порядку.
const (
	iName = iota
	iPrivate
	iAddress
	iDNS
	iPublic
	iPreshared
	iEndpoint
	nForm
)

var formLabel = [nForm]string{wg.FName, wg.FPrivate, wg.FAddress, wg.FDNS, wg.FPublic, wg.FPreshared, wg.FEndpoint}

// formHint — что вписать в пустое поле.
var formHint = [nForm]string{
	"up to 15 letters, digits, - _ .",
	"PrivateKey from [Interface]",
	"Address from [Interface] · 10.2.0.2/32",
	"DNS from [Interface] · 10.2.0.1",
	"PublicKey from [Peer]",
	"PresharedKey from [Peer] · if there is one",
	"Endpoint from [Peer] · host:port",
}

// formLimit — сколько знаков принимает поле.
var formLimit = [nForm]int{15, 44, 256, 256, 44, 44, 256}

func secretField(i int) bool { return i == iPrivate || i == iPreshared }

// foundConf — конфиг WireGuard в папке загрузок.
type foundConf struct {
	path string
	mod  time.Time
}

// vpnAdd — добавление подключения.
type vpnAdd struct {
	stage  addStage
	dir    string      // папка загрузок
	found  []foundConf // конфиги в ней, новые сверху
	sel    int         // пункт списка: found…, path, manual
	path   []rune
	fields [nForm][]rune
	cur    int           // поле под курсором
	errs   [nForm]string // ошибка поля
	err    string        // ошибка не про поле: файл, сохранение
	extra  wg.Config     // то, чего нет в форме: MTU и keepalive из файла
	source string        // файл, из которого данные; "" — вручную
	saving bool          // помощник пишет конфиг
	picked time.Time     // когда поле выбрали — от этого мигает место ввода
	names  []string      // имена, которые уже заняты
}

// Пункты после найденных конфигов.
const (
	pickPath = iota
	pickManual
	nPickExtra
)

func (a *vpnAdd) items() int { return len(a.found) + nPickExtra }

// wipe затирает введённое: ключи не остаются в памяти дольше нужного.
func (a *vpnAdd) wipe() {
	for i := range a.fields {
		clear(a.fields[i])
		a.fields[i] = nil
	}
	a.extra.Wipe()
}

// downloadsDir — папка загрузок по XDG (user-dirs.dirs), иначе ~/Downloads.
// Тесты подменяют.
var downloadsDir = func() string {
	home, _ := os.UserHomeDir()
	conf := os.Getenv("XDG_CONFIG_HOME")
	if conf == "" {
		conf = filepath.Join(home, ".config")
	}
	if b, err := os.ReadFile(filepath.Join(conf, "user-dirs.dirs")); err == nil {
		for _, l := range strings.Split(string(b), "\n") {
			v, ok := strings.CutPrefix(strings.TrimSpace(l), "XDG_DOWNLOAD_DIR=")
			if !ok {
				continue
			}
			v = strings.ReplaceAll(strings.Trim(v, `"`), "$HOME", home)
			if filepath.IsAbs(v) {
				return v
			}
		}
	}
	return filepath.Join(home, "Downloads")
}

// maxFound — сколько найденных конфигов показывать.
const maxFound = 9

// findConfigs — конфиги WireGuard в папке dir (*.conf, которые
// разбираются), новые сверху.
func findConfigs(dir string) []foundConf {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []foundConf
	for _, e := range ents {
		if !strings.HasSuffix(e.Name(), ".conf") || !e.Type().IsRegular() {
			continue
		}
		p := filepath.Join(dir, e.Name())
		if _, err := loadConfig(p); err != nil {
			continue
		}
		if info, err := e.Info(); err == nil {
			out = append(out, foundConf{p, info.ModTime()})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].mod.After(out[j].mod) })
	return out[:min(len(out), maxFound)]
}

// loadConfig читает и разбирает конфиг провайдера. ~ — домашняя папка.
func loadConfig(p string) (wg.Config, error) {
	if rest, ok := strings.CutPrefix(p, "~/"); ok {
		home, _ := os.UserHomeDir()
		p = filepath.Join(home, rest)
	}
	f, err := os.Open(p)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return wg.Config{}, errors.New("no such file")
		}
		return wg.Config{}, errors.New("can't read the file")
	}
	defer f.Close()
	if st, err := f.Stat(); err != nil || !st.Mode().IsRegular() {
		return wg.Config{}, errors.New("not a file")
	} else if st.Size() > wg.MaxFile {
		return wg.Config{}, errors.New("too big for a config")
	}
	b, err := io.ReadAll(io.LimitReader(f, wg.MaxFile))
	defer clear(b)
	if err != nil {
		return wg.Config{}, errors.New("can't read the file")
	}
	return wg.Parse(string(b))
}

// short — путь для глаз: домашняя папка — «~».
func short(p string) string {
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		if rest, ok := strings.CutPrefix(p, home+"/"); ok {
			return "~/" + rest
		}
	}
	return p
}

// vpnOpenAdd — A: начать добавление.
func (m model) vpnOpenAdd() (tea.Model, tea.Cmd) {
	if m.vpn.add != nil {
		return m, nil
	}
	dir := downloadsDir()
	m.vpn.ask = ""
	m.vpn.add = &vpnAdd{dir: dir, found: findConfigs(dir), names: m.vpn.names()}
	return m, nil
}

// toForm — форма, заполненная из конфига c (source — файл; "" — пустая).
func (a *vpnAdd) toForm(c wg.Config, source string) {
	a.wipe()
	a.stage, a.source, a.err, a.cur, a.picked = addForm, source, "", 0, time.Now()
	a.errs = [nForm]string{}
	a.extra = wg.Config{MTU: c.MTU, Keepalive: c.Keepalive}
	if source == "" {
		a.extra.Keepalive = wg.DefaultKeepalive
		return
	}
	a.fields = [nForm][]rune{
		[]rune(wg.NameFrom(source)), []rune(c.PrivateKey), []rune(strings.Join(c.Address, ", ")),
		[]rune(strings.Join(c.DNS, ", ")), []rune(c.PublicKey), []rune(c.PresharedKey), []rune(c.Endpoint),
	}
	c.Wipe()
	// Ключ, которого в файле нет по-настоящему (скрыт звёздочками, вырезан),
	// — поле пустое, чтобы ключ можно было сразу вставить.
	for _, i := range []int{iPrivate, iPublic, iPreshared} {
		if f := a.fields[i]; len(f) > 0 && wg.CheckKey(formLabel[i], string(f)) != nil {
			clear(a.fields[i])
			a.fields[i], a.errs[i] = nil, "not in the file · paste it"
		}
	}
	// Курсор — на первое поле, которое надо поправить; ошибки заполненных
	// полей видны сразу.
	_, errs, ok := a.check()
	if ok {
		return
	}
	a.err = ""
	first := -1
	for i, e := range errs {
		if e == "" {
			continue
		}
		if first < 0 {
			first = i
		}
		if len(a.fields[i]) > 0 {
			a.errs[i] = e
		}
	}
	if first >= 0 {
		a.cur = first
	}
}

// pick — выбран пункт i списка.
func (a *vpnAdd) pick(i int) {
	a.err = ""
	switch {
	case i < len(a.found):
		c, err := loadConfig(a.found[i].path)
		if err != nil {
			a.err = err.Error()
			return
		}
		a.toForm(c, a.found[i].path)
	case i-len(a.found) == pickPath:
		a.stage, a.path, a.picked = addPath, nil, time.Now()
	default:
		a.toForm(wg.Config{}, "")
	}
}

// back — из пути и формы назад к списку.
func (a *vpnAdd) back() {
	a.wipe()
	a.stage, a.err, a.path = addPick, "", nil
}

// check — что не так с полями (по полю) и подключение, если всё верно.
func (a *vpnAdd) check() (wg.Config, [nForm]string, bool) {
	var errs [nForm]string
	reason := func(err error) string {
		var fe *wg.FieldError
		if errors.As(err, &fe) {
			return fe.Reason
		}
		return err.Error()
	}
	f := func(i int) string { return strings.TrimSpace(string(a.fields[i])) }
	c := a.extra
	c.Name, c.PrivateKey, c.PublicKey, c.PresharedKey, c.Endpoint = f(iName), f(iPrivate), f(iPublic), f(iPreshared), f(iEndpoint)
	if err := wg.CheckName(c.Name); err != nil {
		errs[iName] = reason(err)
	}
	for _, n := range a.names {
		if n == c.Name {
			errs[iName] = "already exists"
		}
	}
	if err := wg.CheckKey(wg.FPrivate, c.PrivateKey); err != nil {
		errs[iPrivate] = reason(err)
	}
	var err error
	if c.Address, err = wg.ParseAddresses(f(iAddress)); err != nil {
		errs[iAddress] = reason(err)
	}
	if c.DNS, err = wg.ParseDNS(f(iDNS)); err != nil {
		errs[iDNS] = reason(err)
	}
	if err := wg.CheckKey(wg.FPublic, c.PublicKey); err != nil {
		errs[iPublic] = reason(err)
	}
	if c.PresharedKey != "" {
		if err := wg.CheckKey(wg.FPreshared, c.PresharedKey); err != nil {
			errs[iPreshared] = reason(err)
		}
	}
	if err := wg.CheckEndpoint(c.Endpoint); err != nil {
		errs[iEndpoint] = reason(err)
	}
	for _, e := range errs {
		if e != "" {
			c.Wipe()
			return wg.Config{}, errs, false
		}
	}
	if err := c.Validate(); err != nil { // MTU и keepalive из файла
		c.Wipe()
		a.err = reason(err)
		return wg.Config{}, errs, false
	}
	return c, errs, true
}

// addKey — клавиша при добавлении. Ctrl+C и пароль системы разбирает key.
func (m model) addKey(msg tea.KeyPressMsg, k string) (tea.Model, tea.Cmd) {
	a := m.vpn.add
	if a.saving {
		return m, nil // ждём помощника
	}
	switch a.stage {
	case addPick:
		switch k {
		case "esc", "backspace", "q":
			m.vpn.add = nil
		case "up", "k":
			a.sel = (a.sel + a.items() - 1) % a.items()
		case "down", "j":
			a.sel = (a.sel + 1) % a.items()
		case "enter":
			a.pick(a.sel)
		case "p":
			a.sel = len(a.found) + pickPath
			a.pick(a.sel)
		case "m":
			a.sel = len(a.found) + pickManual
			a.pick(a.sel)
		}
		return m, nil

	case addPath:
		switch k {
		case "esc":
			a.back()
			return m, nil
		case "backspace":
			if len(a.path) == 0 {
				a.back()
				return m, nil
			}
		case "enter":
			p := strings.TrimSpace(string(a.path))
			if p == "" {
				return m, nil
			}
			c, err := loadConfig(p)
			if err != nil {
				a.err = err.Error()
				return m, nil
			}
			a.toForm(c, p)
			return m, nil
		}
		if text, ok := theme.EditText(msg, a.path, 4096); ok {
			a.path, a.err = text, ""
		}
		return m, nil
	}

	// Форма.
	switch k {
	case "esc":
		a.back()
		return m, nil
	case "up", "shift+tab":
		a.cur, a.picked = (a.cur+nForm-1)%nForm, time.Now()
		return m, nil
	case "down", "tab":
		a.cur, a.picked = (a.cur+1)%nForm, time.Now()
		return m, nil
	case "enter":
		return m.saveAdd()
	}
	if text, ok := theme.EditText(msg, a.fields[a.cur], formLimit[a.cur]); ok {
		a.fields[a.cur], a.errs[a.cur], a.err = text, "", ""
	}
	return m, nil
}

// paste — вставка из буфера в поле добавления: одна строка. Ключ
// вставляется целиком — заменяет то, что было в поле; пробелов в ключах
// не бывает — убираются.
func (a *vpnAdd) paste(text string) {
	text = strings.TrimSpace(strings.SplitN(text, "\n", 2)[0])
	switch a.stage {
	case addPath:
		a.path, a.err = append(a.path, []rune(text)...), ""
	case addForm:
		r := []rune(text)
		if secretField(a.cur) || a.cur == iPublic {
			r = []rune(strings.Map(func(c rune) rune {
				if unicode.IsSpace(c) {
					return -1
				}
				return c
			}, text))
		}
		f := append(a.fields[a.cur], r...)
		if secretField(a.cur) || a.cur == iPublic {
			clear(a.fields[a.cur])
			f = r
		}
		a.fields[a.cur], a.errs[a.cur], a.err = f[:min(len(f), formLimit[a.cur])], "", ""
	}
}

// saveAdd — Enter в форме: показать ошибку поля, перейти к незаполненному
// или сохранить.
func (m model) saveAdd() (tea.Model, tea.Cmd) {
	a := m.vpn.add
	a.err = ""
	c, errs, ok := a.check()
	if !ok {
		if a.err != "" {
			return m, nil
		}
		first := -1
		for i, e := range errs {
			if e != "" {
				first = i
				break
			}
		}
		switch {
		case errs[a.cur] != "" && len(a.fields[a.cur]) > 0:
			a.errs[a.cur] = errs[a.cur] // заполнено неверно — сказать, что не так
		case first == a.cur:
			a.errs[a.cur] = errs[a.cur] // Enter на пустом обязательном
		default:
			a.cur, a.picked = first, time.Now()
			if len(a.fields[first]) > 0 {
				a.errs[first] = errs[first]
			}
		}
		return m, nil
	}
	a.saving, a.errs = true, [nForm]string{}
	m.vpn.authFor = authForAdd
	w := m.w
	return m, func() tea.Msg {
		err := w.vpnAdd(c)
		name := c.Name
		c.Wipe()
		return vpnAddedMsg{name, err}
	}
}

func (a *vpnAdd) hints() []theme.KeyHint {
	switch {
	case a.saving:
		return nil
	case a.stage == addPick:
		return []theme.KeyHint{{Key: "enter", Do: "select"}, {Key: "p", Do: "path"}, {Key: "m", Do: "manually"}, {Key: "esc", Do: "close"}}
	case a.stage == addPath:
		return []theme.KeyHint{{Key: "enter", Do: "open"}, {Key: "esc", Do: "back"}}
	}
	return []theme.KeyHint{{Key: "↑↓", Do: "field"}, {Key: "enter", Do: "save"}, {Key: "esc", Do: "back"}}
}

// addLines — строки добавления шириной w.
func addLines(st theme.Styles, a *vpnAdd, auth *authField, w int, now time.Time) []string {
	var out []string
	add := func(selected bool, segs ...seg) { out = append(out, line(st, segs, w, selected, nil)) }
	errSeg := func(e string) seg { return seg{t: "  " + theme.GlyphError + " " + e, c: st.Color(theme.Error)} }
	caret := seg{t: theme.GlyphCaret, c: st.Blink(now, a.picked)}

	switch a.stage {
	case addPick:
		add(false, seg{t: "  add vpn · configs in " + short(a.dir), c: st.Gray[1]})
		if len(a.found) == 0 {
			add(false, seg{t: "    no configs found", c: st.Gray[0]})
		}
		const nameW = 28
		item := func(i int, name, note string) {
			segs := []seg{{t: "  " + name + strings.Repeat(" ", max(nameW-len([]rune(name)), 1)), c: st.Gray[3]}, {t: note, c: st.Gray[1]}}
			if i == a.sel && a.err != "" {
				segs = append(segs, errSeg(a.err))
			}
			add(i == a.sel, segs...)
		}
		now := time.Now()
		for i, f := range a.found {
			name := filepath.Base(f.path)
			if len([]rune(name)) > nameW-2 {
				name = string([]rune(name)[:nameW-3]) + "…"
			}
			item(i, name, ago(now, f.mod))
		}
		item(len(a.found)+pickPath, "path…", "type the path to a config")
		item(len(a.found)+pickManual, "manually…", "type in what the provider gave")
		return out

	case addPath:
		segs := []seg{{t: "  path  ", c: st.Gray[1]}, {t: string(a.path), c: st.Gray[3]}, caret}
		if len(a.path) == 0 {
			segs = append(segs, seg{t: "~/Downloads/vpn.conf", c: st.Gray[0]})
		}
		if a.err != "" {
			segs = append(segs, errSeg(a.err))
		}
		add(false, segs...)
		return out
	}

	head := "  add vpn · type in what the provider gave"
	if a.source != "" {
		head = "  add vpn · from " + short(a.source)
	}
	add(false, seg{t: head, c: st.Gray[1]})
	const labelW = 15
	for i := range nForm {
		mark := " "
		if i == a.cur && !a.saving {
			mark = theme.GlyphCursor
		}
		segs := []seg{{t: mark + " ", c: st.Gray[3]}, {t: formLabel[i] + strings.Repeat(" ", labelW-len(formLabel[i])), c: st.Gray[1]}}
		text := string(a.fields[i])
		if secretField(i) {
			text = strings.Repeat("•", len(a.fields[i]))
		}
		segs = append(segs, seg{t: text, c: st.Gray[3]})
		if i == a.cur && !a.saving {
			segs = append(segs, caret)
		}
		if len(a.fields[i]) == 0 && a.errs[i] == "" { // с ошибкой — только она: обе не влезут
			segs = append(segs, seg{t: formHint[i], c: st.Gray[0]})
		}
		if a.errs[i] != "" {
			segs = append(segs, errSeg(a.errs[i]))
		}
		var bg = st.Tint[theme.Inactive]
		if i != a.cur || a.saving {
			bg = nil
		}
		out = append(out, line(st, segs, w, false, bg))
	}
	switch {
	case auth != nil:
		out = append(out, authLine(st, auth, w, now))
	case a.saving:
		add(false, seg{t: "     saving…", c: st.Gray[1]})
	case a.err != "":
		add(false, seg{t: "   "}, errSeg(a.err))
	}
	return out
}
