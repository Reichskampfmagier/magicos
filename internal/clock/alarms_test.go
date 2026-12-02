package clock

import (
	"testing"
	"time"
)

func alarmStatus(t *testing.T, s *Store, id uint32) Alarm {
	t.Helper()
	for _, a := range s.ListAlarms() {
		if a.ID == id {
			return a
		}
	}
	t.Fatalf("alarm %d not found", id)
	return Alarm{}
}

// Часы в тестах стоят на 23.11.2026 12:00 (fakeStore).
func TestAlarmTodayOrTomorrow(t *testing.T) {
	s, now, _ := fakeStore(t)
	later, _ := s.AddAlarm(12, 30, 0) // сегодня ещё будет
	passed, _ := s.AddAlarm(7, 0, 0)  // сегодня уже прошло — завтра
	exact, _ := s.AddAlarm(12, 0, 0)  // ровно сейчас — тоже завтра
	day := now.Truncate(24 * time.Hour)
	for _, c := range []struct {
		id   uint32
		want time.Time
	}{
		{later, day.Add(12*time.Hour + 30*time.Minute)},
		{passed, day.Add(24*time.Hour + 7*time.Hour)},
		{exact, day.Add(24*time.Hour + 12*time.Hour)},
	} {
		a := alarmStatus(t, s, c.id)
		if a.Status != On || a.At != c.want.UnixMilli() {
			t.Errorf("alarm %d: %+v, want at %v", c.id, a, c.want)
		}
	}
}

func TestAlarmRingsAndOff(t *testing.T) {
	s, now, changes := fakeStore(t)
	id, _ := s.AddAlarm(12, 1, 0)
	*now = now.Add(59 * time.Second)
	s.check()
	if a := alarmStatus(t, s, id); a.Status != On {
		t.Fatalf("too early: %+v", a)
	}
	before := *changes
	*now = now.Add(time.Second) // 12:01:00
	s.check()
	if a := alarmStatus(t, s, id); a.Status != Ringing || a.At != 0 {
		t.Fatalf("should ring: %+v", a)
	}
	if *changes != before+1 {
		t.Fatalf("no Changed on ring")
	}
	// Будильник одноразовый: погасили — выключен, сам больше не сработает.
	must(t, s.AlarmOff(id))
	*now = now.Add(24 * time.Hour)
	s.check()
	if a := alarmStatus(t, s, id); a.Status != Off {
		t.Fatalf("after off: %+v", a)
	}
	// Включили снова — ближайшее 12:01, то есть завтра.
	must(t, s.AlarmOn(id))
	want := time.Date(2026, 11, 25, 12, 1, 0, 0, time.UTC)
	if a := alarmStatus(t, s, id); a.Status != On || a.At != want.UnixMilli() {
		t.Fatalf("on again: %+v", a)
	}
}

// После сна компьютера проспанный будильник срабатывает при первой проверке.
func TestAlarmAfterSleep(t *testing.T) {
	s, now, _ := fakeStore(t)
	id, _ := s.AddAlarm(7, 0, 0)   // завтра в 7:00
	*now = now.Add(30 * time.Hour) // проснулись послезавтра в 18:00
	s.check()
	if a := alarmStatus(t, s, id); a.Status != Ringing {
		t.Fatalf("after sleep: %+v", a)
	}
}

func TestAlarmEditRenameRemove(t *testing.T) {
	s, _, _ := fakeStore(t)
	id, _ := s.AddAlarm(7, 0, 0)
	must(t, s.AlarmOff(id))
	must(t, s.SetAlarm(id, 13, 15, 0)) // правка включает
	if a := alarmStatus(t, s, id); a.Status != On || a.Hour != 13 || a.Minute != 15 {
		t.Fatalf("after set: %+v", a)
	}
	must(t, s.RenameAlarm(id, "  подъём  "))
	if a := alarmStatus(t, s, id); a.Name != "подъём" {
		t.Fatalf("name = %q", a.Name)
	}
	for _, bad := range [][2]int{{24, 0}, {0, 60}, {-1, 0}} {
		if _, err := s.AddAlarm(bad[0], bad[1], 0); err != ErrBadTime {
			t.Errorf("add %v: %v", bad, err)
		}
	}
	// У будильников свои номера: таймер с тем же номером — не помеха.
	tid, _ := s.Add(time.Minute)
	if tid != id {
		t.Fatalf("ids: timer %d, alarm %d", tid, id)
	}
	must(t, s.RemoveAlarm(id))
	if len(s.ListAlarms()) != 0 || len(s.List()) != 1 {
		t.Fatalf("remove alarm touched timers")
	}
	if err := s.AlarmOn(id); err != ErrNotFound {
		t.Fatalf("on removed: %v", err)
	}
}

// Без идущих таймеров служба всё равно сверяется с часами, если есть
// включённый будильник, и перестаёт, когда ждать нечего.
func TestAlarmSchedulesCheck(t *testing.T) {
	s, _, _ := fakeStore(t)
	planned := 0
	s.after = func(d time.Duration, f func()) func() bool {
		if d > CheckEvery {
			t.Errorf("check in %v, want ≤ %v", d, CheckEvery)
		}
		planned++
		return func() bool { return true }
	}
	id, _ := s.AddAlarm(7, 0, 0)
	if planned == 0 {
		t.Fatal("alarm on, but no check planned")
	}
	must(t, s.AlarmOff(id))
	planned = 0
	s.check()
	if planned != 0 {
		t.Fatal("nothing to wait for, but check planned")
	}
}

// Дни недели: бит 0 — понедельник.
const (
	mo Days = 1 << iota
	tu
	we
	th
	fr
	sa
	su
)

func TestNextAtDays(t *testing.T) {
	mon := time.Date(2026, 11, 23, 12, 0, 0, 0, time.UTC) // понедельник, 12:00
	at := func(day, h, m int) time.Time { return time.Date(2026, 11, day, h, m, 0, 0, time.UTC) }
	for _, c := range []struct {
		name string
		h, m int
		days Days
		want time.Time
	}{
		{"без дней, сегодня ещё будет", 13, 0, 0, at(23, 13, 0)},
		{"будни, сегодня ещё будет", 13, 0, mo | tu | we | th | fr, at(23, 13, 0)},
		{"будни, сегодня прошло — вторник", 7, 0, mo | tu | we | th | fr, at(24, 7, 0)},
		{"только пятница", 7, 0, fr, at(27, 7, 0)},
		{"выходные", 9, 0, sa | su, at(28, 9, 0)},
		{"только понедельник, прошло — через неделю", 7, 0, mo, at(30, 7, 0)},
		{"только понедельник, ровно сейчас — через неделю", 12, 0, mo, at(30, 12, 0)},
	} {
		if got := nextAt(mon, c.h, c.m, c.days); !got.Equal(c.want) {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}

func TestAlarmStop(t *testing.T) {
	s, now, _ := fakeStore(t)
	once, _ := s.AddAlarm(12, 1, 0)
	daily, _ := s.AddAlarm(12, 1, mo|tu|we|th|fr)
	if err := s.AlarmStop(once); err != ErrState {
		t.Fatalf("stop not ringing: %v", err)
	}
	*now = now.Add(time.Minute)
	s.check()
	for _, id := range []uint32{once, daily} {
		if a := alarmStatus(t, s, id); a.Status != Ringing {
			t.Fatalf("alarm %d: %+v", id, a)
		}
	}
	must(t, s.AlarmStop(once))
	must(t, s.AlarmStop(daily))
	if a := alarmStatus(t, s, once); a.Status != Off {
		t.Fatalf("one-shot after stop: %+v", a)
	}
	// С повтором — остаётся включённым до завтра, вторника.
	want := time.Date(2026, 11, 24, 12, 1, 0, 0, time.UTC)
	if a := alarmStatus(t, s, daily); a.Status != On || a.At != want.UnixMilli() || a.Days != mo|tu|we|th|fr {
		t.Fatalf("repeating after stop: %+v", a)
	}
	// Выключить можно и повторяющийся.
	must(t, s.AlarmOff(daily))
	if a := alarmStatus(t, s, daily); a.Status != Off {
		t.Fatalf("repeating off: %+v", a)
	}
	if _, err := s.AddAlarm(7, 0, AllDays+1); err != ErrBadTime {
		t.Fatalf("bad days: %v", err)
	}
}
