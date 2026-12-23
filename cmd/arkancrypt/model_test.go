package main

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"magicos/internal/polkit"
	"magicos/internal/theme"
)

var (
	sealed  = snapMsg{exists: true, free: MinFree}
	opened  = snapMsg{exists: true, free: MinFree, s: archState{Stage: stMounted, Mount: "/m"}}
	halfway = snapMsg{exists: true, free: MinFree, s: archState{Stage: stUnlocked}}
)

func loaded(t *testing.T, sn snapMsg) model {
	return feed(newModel(testPaths(t), udisks{}, nil), sn)
}

func paste(m model, s string) model { return feed(m, tea.PasteMsg{Content: s}) }

// Вставка: в поле, где каретка; несколько строк и слишком длинное — отказ, а не
// обрезка: обрезанный пароль не подошёл бы нигде.
func TestPaste(t *testing.T) {
	m := key(loaded(t, sealed), 'f', "f")
	if m = paste(m, "a secret\n"); string(m.pass.text) != "a secret" {
		t.Errorf("pasted %q", string(m.pass.text))
	}
	if m = paste(m, "two\nlines"); string(m.pass.text) != "a secret" || m.status != string(errLines) {
		t.Errorf("lines: %q, status %q", string(m.pass.text), m.status)
	}
	if m = paste(m, strings.Repeat("я", PassLimit)); string(m.pass.text) != "a secret" || m.status != string(errTooLong) {
		t.Errorf("too long: %d characters, status %q", len(m.pass.text), m.status)
	}
	if m = key(m, 'x', "x"); m.status != "" || string(m.pass.text) != "a secretx" {
		t.Errorf("typing must clear the error: %q %q", m.status, string(m.pass.text))
	}
	if m = paste(loaded(t, sealed), "text"); len(m.pass.text) != 0 {
		t.Error("pasted with no field")
	}

	m = key(loaded(t, snapMsg{free: MinFree}), 'f', "f")
	if m = paste(m, "first password"); !m.creating || string(m.pass.text) != "first password" {
		t.Fatalf("new archive: creating %v, %q", m.creating, string(m.pass.text))
	}
	if m = paste(key(m, tea.KeyEnter, ""), "second"); string(m.repeat.text) != "second" || string(m.pass.text) != "first password" {
		t.Errorf("repeat %q", string(m.repeat.text))
	}
}

// Набирают длиннее предела — отказ, а не тихая потеря букв.
func TestTypeTooLong(t *testing.T) {
	m := paste(key(loaded(t, sealed), 'f', "f"), strings.Repeat("a", PassLimit))
	if m = key(m, 'b', "b"); len(m.pass.text) != PassLimit || m.status != string(errTooLong) {
		t.Errorf("%d characters, status %q", len(m.pass.text), m.status)
	}
}

// Новый пароль: короткий — предупреждение, похожий на ключ восстановления —
// отказ, разные — заново.
func TestNewPassword(t *testing.T) {
	create := func(a, b string) (model, tea.Cmd) {
		m := key(loaded(t, snapMsg{free: MinFree}), 'f', "f")
		m = key(paste(m, a), tea.KeyEnter, "")
		m = paste(m, b)
		next, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
		return next.(model), cmd
	}
	m := key(paste(key(loaded(t, snapMsg{free: MinFree}), 'f', "f"), "short"), tea.KeyEnter, "")
	if m.status != weakNote || m.statusS != theme.Paused || m.field != 1 {
		t.Errorf("weak: %q, field %d", m.status, m.field)
	}
	if m, _ = create("one password", "other password"); m.working != "" || m.field != 0 || len(m.pass.text) != 0 || m.status != string(errDiffer) {
		t.Errorf("different: working %q, field %d, status %q", m.working, m.field, m.status)
	}
	k, _ := newRecoveryKey()
	if m, _ = create(string(k), string(k)); m.working != "" || m.status != string(errPassIsKey) {
		t.Errorf("like a key: working %q, status %q", m.working, m.status)
	}
	if m, _ = create("a good password", "a good password"); m.working != "creating" || m.creating || len(m.pass.text) != 0 {
		t.Errorf("good: working %q, field left %v", m.working, m.creating)
	}
}

// Открыть нельзя — почему, видно сразу, а не после пароля.
func TestOpenKeyRefuses(t *testing.T) {
	low := sealed
	low.free = MinFree - 1
	if m := key(loaded(t, low), 'f', "f"); m.asking || !strings.Contains(m.status, "low space") {
		t.Errorf("low space: asking %v, %q", m.asking, m.status)
	}
	bad := sealed
	bad.fault = "damaged · not an encrypted archive"
	if m := key(loaded(t, bad), tea.KeyEnter, ""); m.asking || m.status != bad.fault {
		t.Errorf("fault: asking %v, %q", m.asking, m.status)
	}
	other := opened
	other.s.Other = true
	for _, k := range []rune{'f', 'o', 's', tea.KeyEnter} {
		if m := key(loaded(t, other), k, ""); m.asking || m.confirm != "" || m.settings || m.working != "" {
			t.Errorf("%c acts on someone else's archive", k)
		}
	}
}

// Вопросы: та же клавиша его не снимает и не подтверждает, другая снимает,
// Enter подтверждает.
func TestConfirms(t *testing.T) {
	for _, c := range []struct {
		sn   snapMsg
		key  rune
		what string
		work string
	}{
		{opened, 'f', "close", "closing"},
		{halfway, 'f', "close", "closing"},
		{halfway, 'o', "open", "opening"},
		{sealed, 'b', "backup", "backing up"},
	} {
		m := key(loaded(t, c.sn), c.key, string(c.key))
		if m.confirm != c.what {
			t.Fatalf("%c: question %q", c.key, m.confirm)
		}
		if m = key(m, c.key, string(c.key)); m.confirm != c.what || m.working != "" {
			t.Errorf("%c twice: question %q, working %q", c.key, m.confirm, m.working)
		}
		if n := key(m, 'z', "z"); n.confirm != "" || n.working != "" {
			t.Errorf("%c then z: question %q, working %q", c.key, n.confirm, n.working)
		}
		if m = key(m, tea.KeyEnter, ""); m.confirm != "" || m.working != c.work {
			t.Errorf("%c then enter: question %q, working %q", c.key, m.confirm, m.working)
		}
	}
	if m := key(loaded(t, halfway), tea.KeyEnter, ""); m.working != "" || m.asking {
		t.Error("enter without a question acts on a half open archive")
	}
	// Закрыли снаружи — спрашивать уже не о чем.
	if m := feed(key(loaded(t, opened), 'f', "f"), sealed); m.confirm != "" {
		t.Errorf("question %q about a closed archive", m.confirm)
	}
}

// Esc отменяет открытие и бэкап, закрытие — нет: его прервать нельзя.
func TestEscCancels(t *testing.T) {
	m := key(key(loaded(t, sealed), 'b', "b"), tea.KeyEnter, "")
	if hs := m.hints(); len(hs) != 1 || hs[0].Key != "esc" {
		t.Errorf("hints %v", hs)
	}
	if m = key(m, tea.KeyEscape, ""); !m.stopping || m.working != "backing up" {
		t.Errorf("stopping %v, working %q", m.stopping, m.working)
	}
	if m = feed(m, backupMsg{err: errCanceled}); m.working != "" || m.statusS != theme.Inactive || m.status != "canceled" {
		t.Errorf("after: working %q, %v %q", m.working, m.statusS, m.status)
	}
	m = key(key(loaded(t, opened), 'f', "f"), tea.KeyEnter, "")
	if m = key(m, tea.KeyEscape, ""); m.stopping || m.working != "closing" || m.quit {
		t.Errorf("closing was interrupted: %v %q", m.stopping, m.working)
	}
}

// Неверный пароль: архив заперт, поле снова ждёт. Пока шло открытие, снимки
// его промежуточного состояния на экран не попадают.
func TestWrongPasswordAsksAgain(t *testing.T) {
	m := letters(key(loaded(t, sealed), 'f', "f"), "nope")
	m = key(m, tea.KeyEnter, "")
	if m.working != "opening" || m.asking {
		t.Fatalf("working %q, asking %v", m.working, m.asking)
	}
	mid := sealed
	mid.s.Stage = stLoop
	m = feed(m, mid)
	m = feed(m, doneMsg{err: errWrongPass})
	if !m.asking || len(m.pass.text) != 0 || m.working != "" || m.statusS != theme.Error {
		t.Errorf("asking %v, working %q, status %q", m.asking, m.working, m.status)
	}
	if _, word := m.view(); word != "sealed" {
		t.Errorf("state %q", word)
	}
}

// Закрыть не дали: видно, кто держит; архив остаётся открытым.
func TestCloseRefused(t *testing.T) {
	m := key(key(loaded(t, opened), 'f', "f"), tea.KeyEnter, "")
	m = feed(m, doneMsg{closing: true, err: errBusy, holders: []holder{{PID: 7, Name: "nvim"}}})
	if state, word := m.view(); state != theme.Busy || word != "busy" || m.statusS != theme.Busy {
		t.Errorf("state %v %q, status %v %q", state, word, m.statusS, m.status)
	}
}

// Снимок, начатый до конца работы, не возвращает на экран прошлое.
func TestStaleSnapshot(t *testing.T) {
	m := key(key(loaded(t, opened), 'f', "f"), tea.KeyEnter, "")
	m = feed(m, doneMsg{closing: true})
	if m = feed(m, opened); m.snap.s.Stage != stClosed {
		t.Fatal("old snapshot accepted")
	}
	fresh := sealed
	fresh.gen = m.gen
	fresh.used = 7
	if m = feed(m, fresh); m.snap.used != 7 {
		t.Error("new snapshot ignored")
	}
}

// Снимки снимаются по одному, и цепочка обновлений одна, сколько бы работ ни
// кончилось.
func TestOneRefreshChain(t *testing.T) {
	m := newModel(testPaths(t), udisks{}, nil)
	if m.refresh() == nil || m.refresh() != nil || !m.again {
		t.Fatal("two snapshots at once")
	}
	m = feed(m, sealed) // кончился первый — сразу второй
	if !m.looking || m.again || m.waiting {
		t.Fatalf("looking %v, again %v, waiting %v", m.looking, m.again, m.waiting)
	}
	m = feed(m, sealed)
	if m.looking || !m.waiting {
		t.Fatalf("looking %v, waiting %v", m.looking, m.waiting)
	}
	m = feed(m, refreshMsg{})
	m = feed(m, sealed)
	if m.looking || !m.waiting {
		t.Errorf("second round: looking %v, waiting %v", m.looking, m.waiting)
	}
}

// Мигание — один таймер: второе событие нового не заводит.
func TestOneTimer(t *testing.T) {
	m := loaded(t, sealed)
	if m.ticking {
		t.Fatal("ticks while nothing blinks")
	}
	if m = key(m, 'f', "f"); !m.ticking {
		t.Fatal("caret does not blink")
	}
	if cmd := m.tick(); cmd != nil {
		t.Error("second timer")
	}
	m = key(m, tea.KeyEscape, "")
	if m = feed(m, pulseMsg(time.Now())); m.ticking {
		t.Error("ticks after the field is gone")
	}
}

// Опрос раскладки: новый кончает прошлый, без полей — кончается сам.
func TestOneLayoutChain(t *testing.T) {
	m := key(loaded(t, sealed), 'f', "f")
	old := layoutMsg{m.layoutID, "Russian"}
	next, cmd := m.Update(old)
	if m = next.(model); m.layout != "Russian" || cmd == nil {
		t.Fatalf("layout %q", m.layout)
	}
	m = key(key(m, tea.KeyEscape, ""), 'f', "f")
	if m = feed(m, layoutMsg{old.id, "French"}); m.layout == "French" {
		t.Error("old chain still runs")
	}
}

// win+shift+a при открытом окне: закрывает его, а посреди работы — нет.
func TestToggle(t *testing.T) {
	m := loaded(t, opened)
	busy := m
	busy.working = "closing"
	ack := make(chan struct{})
	if busy = feed(busy, toggleMsg{ack}); busy.quit {
		t.Error("window left in the middle of work")
	}
	select {
	case <-ack:
	default:
		t.Error("not acknowledged")
	}
	if m = feed(m, toggleMsg{}); !m.quit {
		t.Error("window stays")
	}
}

// h: терминал сообщает об отпускании — подсказки, пока держат; не сообщает —
// переключатель, и любая другая клавиша их убирает.
func TestHelpKey(t *testing.T) {
	h := tea.KeyPressMsg{Code: 'h', Text: "h"}
	again := h
	again.IsRepeat = true

	m := loaded(t, opened)
	m.releases = true
	m = feed(feed(m, h), again)
	if !m.help {
		t.Fatal("not shown while held")
	}
	if m = feed(m, tea.KeyReleaseMsg{Code: 'h', Text: "h"}); m.help {
		t.Error("still shown after release")
	}

	m = loaded(t, opened)
	if m = feed(m, h); !m.help {
		t.Fatal("not shown")
	}
	if n := feed(m, h); n.help {
		t.Error("second press must hide")
	}
	if m = key(m, 'z', "z"); m.help {
		t.Error("another key must hide")
	}
}

// Окно тревожной кнопки, которым начали пользоваться, само не закроется.
func TestPoppedWindowStays(t *testing.T) {
	m := loaded(t, sealed)
	m.panicPopped = true
	if n := feed(m, closeMsg{}); !n.quit {
		t.Error("untouched window must close by itself")
	}
	m = key(m, 'f', "f")
	if m = feed(m, closeMsg{}); m.quit {
		t.Error("closed while typing a password")
	}
}

// Пароль системы: спрашивают, пока идёт работа, — поле; просто так — отказ.
// Esc — отказ; ответ на прошлый запрос новому полю не мешает.
func TestAuthField(t *testing.T) {
	req := func() polkit.Request { return polkit.Request{User: "u", Done: make(chan struct{})} }
	m := loaded(t, sealed)
	if m = feed(m, authRequestMsg{req()}); m.auth != nil {
		t.Fatal("field shown while nothing is going on")
	}
	m.working = "opening"
	first := req()
	if m = feed(m, authRequestMsg{first}); m.auth == nil {
		t.Fatal("no field")
	}
	if m = paste(letters(m, "pw"), "123"); string(m.auth.text.text) != "pw123" {
		t.Errorf("text %q", string(m.auth.text.text))
	}
	m = feed(m, authResultMsg{first, polkit.ErrWrongPassword})
	if m.auth == nil || m.auth.err != "wrong password" {
		t.Error("wrong password not shown")
	}
	if n := feed(m, authGoneMsg{req()}); n.auth == nil {
		t.Error("someone else's request closed the field")
	}
	if n := feed(m, authGoneMsg{first}); n.auth != nil {
		t.Error("field stays after its request is over")
	}
	if m = key(m, tea.KeyEscape, ""); m.auth != nil || m.quit {
		t.Error("esc must only refuse")
	}
}

// Окно закрыли посреди работы: она доделывается, и плохой конец не пропадает.
func TestLateResults(t *testing.T) {
	j := newJobs()
	key := []byte("0000-1111")
	seen := j.do(func() tea.Msg { return doneMsg{closing: true} })
	if msg := j.take(seen().(jobMsg)); msg == nil {
		t.Fatal("result lost")
	}
	j.do(func() tea.Msg { <-j.ctx.Done(); return keyMsg{form: formAddKey, key: key} })
	j.do(func() tea.Msg { <-j.ctx.Done(); return doneMsg{closing: true, err: errStillOpen} })
	late := j.finish()
	if len(late) != 2 {
		t.Fatalf("late results %v", late)
	}
	said.reset()
	tellLate([]tea.Msg{backupMsg{err: errCanceled}, backupMsg{path: "/x"}, restoreMsg{err: errNotBackup}})
	if !said.has("no backup · canceled") || !said.has("not restored") || len(said.all) != 2 {
		t.Errorf("said %v", said.all)
	}
	said.reset()
	tellLate(late)
	if !said.has("not closed") || !said.has("recovery key was not shown") || key[0] != 0 {
		t.Errorf("said %v, key %q", said.all, key)
	}
}

// Работа через jobs доходит до окна так же, как в тестах без них.
func TestJobReachesWindow(t *testing.T) {
	m := loaded(t, opened)
	m.jobs = newJobs()
	m.working = "closing"
	cmd := m.jobs.do(func() tea.Msg { return doneMsg{closing: true, err: errStillOpen} })
	if m = feed(m, cmd()); m.working != "" || m.status != string(errStillOpen) {
		t.Errorf("working %q, status %q", m.working, m.status)
	}
	if late := m.jobs.finish(); len(late) != 0 {
		t.Errorf("reported twice: %v", late)
	}
}

// Длинная ошибка видна целиком; полям пароля место есть всегда; предупреждения,
// которым места нет, сосчитаны.
func TestLongMessages(t *testing.T) {
	m := key(loaded(t, sealed), 'f', "f")
	m.window, m.width, m.height = true, WindowCols, WindowRows
	m.fail(fmt.Errorf("Error mounting /dev/dm-0 at /run/media/u/arkancrypt: wrong fs type, bad superblock"))
	flat := strings.Join(strings.Fields(strings.NewReplacer("│", " ", "─", " ").Replace(ansi.Strip(m.View().Content))), " ")
	for _, want := range []string{"failed · Error mounting", "bad superblock", "password"} {
		if !strings.Contains(flat, want) {
			t.Errorf("no %q in %q", want, flat)
		}
	}

	sn := opened
	sn.free, sn.idleWait, sn.failed, sn.depot = MinFree-1, true, "sleep", "~/Depot is not the archive"
	sn.swaps = []string{"/dev/sda2"}
	m = loaded(t, sn)
	m.window, m.width, m.height = true, WindowCols, WindowRows
	out := ansi.Strip(m.View().Content)
	if !strings.Contains(out, "auto-close failed") || !strings.Contains(out, "+2") {
		t.Errorf("view\n%s", out)
	}
	for i, l := range strings.Split(out, "\n") {
		if w := ansi.StringWidth(l); w != WindowCols {
			t.Errorf("line %d is %d wide: %q", i, w, l)
		}
	}
}

// Имена с широкими знаками и любой длины не ломают рамку.
func TestWideNames(t *testing.T) {
	sn := opened
	sn.holders = []holder{{PID: 1, Name: "漢字漢字"}, {PID: 22, Name: "vim"}, {PID: 3, Name: strings.Repeat("ш", 40)}}
	m := loaded(t, sn)
	m.window, m.width, m.height = true, WindowCols, WindowRows
	for _, panicking := range []bool{false, true} {
		m.panicView = panicking
		for i, l := range strings.Split(ansi.Strip(m.View().Content), "\n") {
			if w := ansi.StringWidth(l); w != WindowCols {
				t.Errorf("line %d is %d wide: %q", i, w, l)
			}
		}
	}
}

// Ключ восстановления в узком окне — группами, но целиком; не влезает никак —
// его и не добавить.
func TestKeyScreenWidths(t *testing.T) {
	k, _ := newRecoveryKey()
	for _, w := range []int{WindowCols, 50, 40, 30, 20, 14} {
		m := loaded(t, opened)
		m.window, m.width, m.height, m.shownKey = true, w, WindowRows, k
		out := ansi.Strip(m.View().Content)
		got := strings.NewReplacer("│", "", " ", "", "\n", "").Replace(out)
		if m.keyFits() != strings.Contains(got, string(k)) {
			t.Errorf("width %d: fits %v, but the screen is\n%s", w, m.keyFits(), out)
		}
		if w >= 30 && !m.keyFits() {
			t.Errorf("width %d: must fit", w)
		}
	}
	m := loaded(t, opened)
	m.window, m.width, m.height, m.settings, m.slots, m.setSel = true, 8, 5, true, 1, setRecovery
	if m = key(m, tea.KeyEnter, ""); m.form != formNone || m.status != string(errSmall) {
		t.Errorf("form %d, status %q", m.form, m.status)
	}
}

// Службы автозакрытия нет — окно запускает её само, а предупреждает, только
// если не помогло.
func TestWindowStartsWatch(t *testing.T) {
	sn := opened
	sn.noWatch = true
	services.reset()
	m, _ := drain(t, newModel(testPaths(t), udisks{}, nil), func() tea.Msg { return sn })
	if !services.has("start --no-block " + WatchUnit) {
		t.Errorf("not started: %v", services.all)
	}
	if m.snap.noWatch {
		t.Error("warns at once")
	}
	m.noWatchAt = time.Now().Add(-2 * WatchGrace)
	sn.gen = m.gen
	if m = feed(m, sn); !m.snap.noWatch {
		t.Error("never warns")
	}
}

// Ошибки словом: свои — как есть, чужие — с «failed», отказ человека — не
// ошибка.
func TestExplain(t *testing.T) {
	for _, c := range []struct {
		err  error
		want string
		st   theme.State
	}{
		{errBusy, "files in use", theme.Busy},
		{fmt.Errorf("x: %w", errWrongPass), "wrong password", theme.Error},
		{detail{errHeldOthers, "held by root or by x"}, "held by root or by x", theme.Error},
		{polkit.ErrCanceled, "canceled", theme.Inactive},
		{failedErr("one\ntwo"), "failed · one", theme.Error},
		{errors.New("tar: \x1b[31mred"), "failed · tar: ", theme.Error},
		{&os.PathError{Op: "open", Path: "/x", Err: os.ErrPermission}, "failed · open /x", theme.Error},
	} {
		got := explain(c.err)
		if !strings.HasPrefix(got, c.want) || strings.Contains(got, "\x1b") || errState(c.err) != c.st {
			t.Errorf("%v: %q %v", c.err, got, errState(c.err))
		}
	}
}
