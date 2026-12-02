package clock

import (
	"encoding/json"
	"reflect"
	"testing"
	"time"
)

// restored — состояние s, прошедшее через JSON (как через файл) и
// поднятое в новой службе, у которой часы показывают at.
func restored(t *testing.T, s *Store, at time.Time) *Store {
	t.Helper()
	data, err := json.Marshal(s.State())
	if err != nil {
		t.Fatal(err)
	}
	var st State
	if err := json.Unmarshal(data, &st); err != nil {
		t.Fatal(err)
	}
	r, now, _ := fakeStore(t)
	*now = at
	r.Restore(st)
	return r
}

func TestRestoreKeepsEverything(t *testing.T) {
	s, now, _ := fakeStore(t)

	paused, _ := s.Add(time.Minute)
	must(t, s.Start(paused))
	*now = now.Add(20 * time.Second)
	must(t, s.Pause(paused))
	must(t, s.Rename(paused, "tea"))
	running, _ := s.Add(time.Hour)
	must(t, s.Start(running))
	alarm, _ := s.AddAlarm(7, 30, 1<<0|1<<4)
	off, _ := s.AddAlarm(9, 0, 0)
	must(t, s.AlarmOff(off))
	watch := s.AddStopwatch()
	ev, _ := s.AddEvent(now.Add(48*time.Hour), "dentist")
	must(t, s.MoveTimer(running, -1)) // свой порядок тоже сохраняется
	must(t, s.SetVolume(0))           // и громкость, даже нулевая

	r := restored(t, s, *now)
	if got, want := r.List(), s.List(); len(got) != 2 || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("timers: %+v, want %+v", got, want)
	}
	if got, want := r.ListAlarms(), s.ListAlarms(); len(got) != 2 || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("alarms: %+v, want %+v", got, want)
	}
	if got, want := r.ListStopwatches(), s.ListStopwatches(); len(got) != 1 || !reflect.DeepEqual(got[0], want[0]) {
		t.Fatalf("stopwatches: %+v, want %+v", got, want)
	}
	if got, want := r.ListEvents(), s.ListEvents(); len(got) != 1 || got[0] != want[0] {
		t.Fatalf("events: %+v, want %+v", got, want)
	}

	if r.Volume() != 0 {
		t.Fatalf("volume %d, want 0", r.Volume())
	}

	// Новые номера не совпадают со старыми.
	if id, _ := r.Add(time.Second); id <= running || id <= paused {
		t.Fatalf("new timer id %d reuses an old one", id)
	}
	if id, _ := r.AddAlarm(1, 0, 0); id <= alarm || id <= off {
		t.Fatalf("new alarm id %d reuses an old one", id)
	}
	if id := r.AddStopwatch(); id <= watch {
		t.Fatalf("new stopwatch id %d reuses an old one", id)
	}
	if id, _ := r.AddEvent(now.Add(time.Hour), "x"); id <= ev {
		t.Fatalf("new event id %d reuses an old one", id)
	}
}

// Компьютер был выключен: всё, чей срок прошёл, срабатывает сразу после
// старта, а секундомер засчитывает и это время.
func TestRestoreFiresWhatWasMissed(t *testing.T) {
	s, now, _ := fakeStore(t) // 12:00
	timer, _ := s.Add(10 * time.Minute)
	must(t, s.Start(timer))
	alarm, _ := s.AddAlarm(13, 0, 0)
	ev, _ := s.AddEvent(now.Add(30*time.Minute), "call")
	later, _ := s.AddEvent(now.Add(48*time.Hour), "trip")
	watch := s.AddStopwatch()

	r := restored(t, s, now.Add(2*time.Hour)) // включили в 14:00
	r.check()

	if x := r.List()[0]; x.ID != timer || x.Status != Alert {
		t.Fatalf("timer: %+v", x)
	}
	if x := r.ListAlarms()[0]; x.ID != alarm || x.Status != Ringing {
		t.Fatalf("alarm: %+v", x)
	}
	for _, e := range r.ListEvents() {
		if (e.ID == ev) != (e.Status == Ringing) || (e.ID == later && e.Status != On) {
			t.Fatalf("event: %+v", e)
		}
	}
	w := r.ListStopwatches()[0]
	if w.ID != watch || w.Elapsed(now.Add(2*time.Hour)) != 2*time.Hour {
		t.Fatalf("stopwatch: %+v", w)
	}
}

func TestRestoreSkipsNonsense(t *testing.T) {
	r, _, _ := fakeStore(t)
	r.Restore(State{
		Timers:      []Timer{{ID: 1, Status: "boom", Total: 1000}, {ID: 2, Status: Wait, Total: 0}, {ID: 3, Status: Wait, Total: 5000, Left: 1}},
		Alarms:      []Alarm{{ID: 1, Status: On, Hour: 25}, {ID: 2, Status: Seen, Hour: 1}},
		Stopwatches: []Stopwatch{{ID: 0, Status: Run}},
		Events:      []Event{{ID: 1, Status: On, Name: "  "}},
	})
	if l := r.List(); len(l) != 1 || l[0].ID != 3 || l[0].Left != 5000 {
		t.Fatalf("timers: %+v", l)
	}
	if len(r.ListAlarms())+len(r.ListStopwatches())+len(r.ListEvents()) != 0 {
		t.Fatal("nonsense restored")
	}
}

// В файле первой версии громкости ещё не было — берётся обычная.
func TestRestoreOldFileVolume(t *testing.T) {
	r, _, _ := fakeStore(t)
	must(t, r.SetVolume(10))
	r.Restore(State{Version: 1})
	if r.Volume() != DefaultVolume {
		t.Fatalf("volume %d, want %d", r.Volume(), DefaultVolume)
	}
}

func TestRinging(t *testing.T) {
	s, now, _ := fakeStore(t)
	id, _ := s.Add(time.Second)
	must(t, s.Start(id))
	if s.Ringing() != 0 {
		t.Fatal("ringing before the deadline")
	}
	*now = now.Add(time.Second)
	s.check()
	if s.Ringing() != 1 {
		t.Fatal("not ringing after the deadline")
	}
	must(t, s.Reset(id))
	if s.Ringing() != 0 {
		t.Fatal("still ringing after reset")
	}
	if s.SetVolume(101) == nil || s.SetVolume(-1) == nil {
		t.Fatal("bad volume accepted")
	}
}

// Время сна переживает перезапуск; в старом файле его нет — по умолчанию;
// подъём, равный отбою, и время вне суток не принимаются.
func TestSleepState(t *testing.T) {
	s := NewStore(func() {})
	if s.Sleep() != DefaultSleep {
		t.Fatalf("default %+v", s.Sleep())
	}
	want := Sleep{On: false, Wake: 6*60 + 30, Bed: 22 * 60}
	must(t, s.SetSleep(want))
	r := NewStore(func() {})
	r.Restore(s.State())
	if r.Sleep() != want {
		t.Fatalf("restored %+v", r.Sleep())
	}
	s.SetDaylight(false)
	s.SetCompact(true)
	r.Restore(s.State())
	if r.Daylight() || !r.Compact() {
		t.Fatal("daylight off or compact on not restored")
	}
	r.Restore(State{Version: 2})
	if r.Sleep() != DefaultSleep || r.Daylight() != DefaultDaylight || r.Compact() != DefaultCompact {
		t.Fatalf("old file %+v %v", r.Sleep(), r.Daylight())
	}
	for _, bad := range []Sleep{{Wake: 60, Bed: 60}, {Wake: -1, Bed: 60}, {Wake: 60, Bed: 24 * 60}} {
		if s.SetSleep(bad) == nil {
			t.Fatalf("accepted %+v", bad)
		}
	}
}
