package main

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

// probe — F на разделе, ответ «минимум» приходит сразу (как от probeCmd).
func probe(t *testing.T, m model) model {
	t.Helper()
	m = press(m, "f")
	if m.space.probing == "" {
		return m // минимум уже знали — поле открылось сразу
	}
	r := m.space.rows()[m.space.row]
	return update(m, probeCmd(m.space.origSeg(r.disk, r.seg))())
}

// F на ntfs-разделе: узнаёт минимум, открывает поле; набранный размер —
// пометка, за разделом появляется свободное место; тот же размер, что был, —
// пометки нет; Esc возвращает как было.
func TestResizePartition(t *testing.T) {
	fakeRun(t, map[string]string{"ntfsresize": "You might resize at 53687091200 bytes or 53688 MB\n"}, nil)
	m := to(t, diskModel(t), "nvme0n1p2") // 200G, за ним 49G свободно
	m = probe(t, m)
	z := m.space.size
	if !z.on || z.low != 55<<30 || z.val != 200<<30 || humanSize(z.top) != "249G" {
		t.Fatalf("field %+v, msg %q", z, m.space.msg)
	}
	if f := frame(m); !strings.Contains(f, "55G–249G") {
		t.Errorf("no range in row:\n%s", f)
	}
	m = press(m, "down")
	if m.space.size.val != 199<<30 {
		t.Errorf("down: %s", humanSize(m.space.size.val))
	}
	m = press(m, "esc")
	if m.space.size.on || len(m.space.resized) != 0 {
		t.Fatal("esc must close the field and change nothing")
	}

	// Сжать до 120G: за разделом — 129G свободно, под Linux.
	m = press(typeIn(probe(t, m), "120"), "enter")
	if op := m.space.resized["/dev/nvme0n1p2"]; op.from != 200<<30 || op.to != 120<<30 {
		t.Fatalf("resized %+v", m.space.resized)
	}
	if f := frame(m); !strings.Contains(f, "was 200G") {
		t.Errorf("no «was» in row:\n%s", f)
	}
	m = press(press(to(t, m, "free 129G"), "f"), "enter")
	if l := m.space.linux; !l.ok || humanSize(l.end-l.start) != "129G" {
		t.Fatalf("linux %+v", l)
	}

	// Обратно 200G — пометки нет, место под Linux сброшено.
	m = press(typeIn(probe(t, to(t, m, "nvme0n1p2")), "200"), "enter")
	if len(m.space.resized) != 0 || m.space.linux.ok {
		t.Fatalf("back to 200G: resized %+v, linux %+v", m.space.resized, m.space.linux)
	}
	to(t, m, "free 49G") // свободное снова как было

	// Вне пределов — подпись, поле открыто; Shift+↑ упирается в край.
	m = press(typeIn(probe(t, m), "10"), "enter")
	if !m.space.size.on || !strings.Contains(m.space.msg, "55G–249G") {
		t.Fatalf("out of range: on %v msg %q", m.space.size.on, m.space.msg)
	}
	m.space.size.text = nil
	for range 10 {
		m = update(m, tea.KeyPressMsg{Code: tea.KeyUp, Mod: tea.ModShift})
	}
	if m.space.size.val != m.space.size.top {
		t.Errorf("shift+up past top: %s", humanSize(m.space.size.val))
	}
	m = press(m, "enter")
	if humanSize(m.space.disks[0].segs[1].size()) != "249G" || len(m.space.disks[0].segs) != 4 {
		t.Errorf("grown: %+v", m.space.disks[0].segs)
	}

	// Удалить раздел с пометкой размера — пометка снимается.
	m = press(press(m, "x"), "enter")
	if len(m.space.resized) != 0 || !m.space.deleted["/dev/nvme0n1p2"] {
		t.Errorf("delete: resized %+v deleted %+v", m.space.resized, m.space.deleted)
	}
}

// Чего не сжать — причина у строки, программы не запускаются.
func TestResizeRefused(t *testing.T) {
	calls := fakeRun(t, nil, nil)
	m := diskModel(t)
	m.space.disks[0].segs[1].fs = "BitLocker"
	m = press(to(t, m, "nvme0n1p2"), "f")
	if m.space.size.on || !strings.Contains(m.space.msg, "bitlocker") {
		t.Errorf("bitlocker: %q", m.space.msg)
	}
	m = press(to(t, m, "nvme0n1p1"), "f")
	if !strings.Contains(m.space.msg, "efi") {
		t.Errorf("esp: %q", m.space.msg)
	}
	if len(*calls) != 0 {
		t.Errorf("ran %v", *calls)
	}
}

// Windows не выключена полностью — причина, поле не открывается.
func TestResizeHibernated(t *testing.T) {
	fakeRun(t, map[string]string{"ntfsresize": "Windows is hibernated, refused to mount."}, map[string]bool{"ntfsresize": true})
	m := probe(t, to(t, diskModel(t), "nvme0n1p2"))
	if !m.space.size.on {
		// Сжать нельзя, но расширить можно: поле от 200G.
		t.Fatalf("grow must still be possible: %q", m.space.msg)
	}
	if m.space.size.low != 200<<30 {
		t.Errorf("low %s", humanSize(m.space.size.low))
	}
}
