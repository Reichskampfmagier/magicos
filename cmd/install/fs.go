package main

import (
	tea "charm.land/bubbletea/v2"

	"magicos/internal/theme"
)

// Файловая система — строка шага layout над шифрованием:
//
//	 ● filesystem  ext4   classic · recommended
//
// Enter — список вариантов под строкой (вложенно), под ним — подсказка к
// варианту под курсором:
//
//	 ● filesystem  ext4
//	     ○ ext4    classic · recommended
//	   › ● btrfs   snapshots · compression
//	     snapshots roll back a bad update · compression saves room
//	     / and /home share one partition
//
//   - ↑↓ — вариант, Enter — выбрать, E и B — выбрать сразу, Esc —
//     закрыть.
//   - btrfs: / и /home — подтома одного раздела и делят место, поэтому
//     размера / нет: его место отходит /home. Обратно на ext4 — / снова
//     100G (или сколько поместится) из /home.

// fsKind — файловая система.
type fsKind int

const (
	fsExt4 fsKind = iota
	fsBtrfs
	nFS
)

var (
	fsNames = [nFS]string{"ext4", "btrfs"}
	fsKeys  = [nFS]string{"e", "b"}
	fsShort = [nFS]string{"classic · recommended", "snapshots · compression"}
	fsHint  = [nFS][2]string{
		{"the classic: fast, simple, nothing to tune", "pick it if unsure"},
		{"snapshots roll back a bad update · compression saves room", "/ and /home share one partition"},
	}
)

// rowFS — строка файловой системы: сразу после размеров.
const rowFS = int(nParts)

// minOf — наименьший размер строки i: у btrfs / отдельного места нет, а
// /home держит и его.
func (f *layoutForm) minOf(i part) int64 {
	if f.fs == fsBtrfs {
		switch i {
		case partRoot:
			return 0
		case partHome:
			return sizeMin[partRoot] + sizeMin[partHome]
		}
	}
	return sizeMin[i]
}

// setFS — выбрать файловую систему: у btrfs место / отходит /home, у ext4
// / снова получает своё из /home.
func (f *layoutForm) setFS(k fsKind) {
	if k == f.fs {
		return
	}
	f.fs = k
	if k == fsBtrfs {
		f.size[partHome] += f.size[partRoot]
		f.size[partRoot] = 0
		return
	}
	root := max(min(int64(rootDefault), f.size[partHome]-sizeMin[partHome]), 0)
	f.size[partRoot], f.size[partHome] = root, f.size[partHome]-root
	f.touched[partRoot] = false
}

// fsRowKey — клавиша на строке filesystem: Enter — список.
func (m model) fsRowKey(k string) (tea.Model, tea.Cmd) {
	f := &m.layout
	if k == "enter" {
		f.fsMenu, f.fsRow = true, f.fs
	}
	return m, nil
}

// fsKey — клавиша в списке файловых систем.
func (m model) fsKey(k string) (tea.Model, tea.Cmd) {
	f := &m.layout
	switch k {
	case "up", "k":
		f.fsRow = max(f.fsRow-1, 0)
		return m, nil
	case "down", "j":
		f.fsRow = min(f.fsRow+1, nFS-1)
		return m, nil
	case "enter":
		f.setFS(f.fsRow)
	default:
		for i, key := range fsKeys {
			if k == key {
				f.setFS(fsKind(i)) // буква варианта — сразу
			}
		}
	}
	f.fsMenu = false // выбрали, Esc или другая клавиша — закрыть
	m.syncDisk()
	return m, nil
}

// fsLines — строка filesystem шириной w и, если открыт, список под ней.
func (m model) fsLines(w int) []string {
	st, f := m.st, &m.layout
	note := fsShort[f.fs]
	if f.fsMenu {
		note = ""
	}
	out := []string{m.layoutRow(f.row == rowFS && !f.fsMenu, 0, theme.Active, st.Active,
		pad("filesystem", 12)+pad(fsNames[f.fs], 6), note, st.Dim, "", w)}
	if !f.fsMenu {
		return out
	}
	for i := range nFS {
		s, gc := theme.Inactive, st.Color(theme.Inactive)
		if i == f.fs {
			s, gc = theme.Active, st.Active
		}
		out = append(out, m.layoutRow(i == f.fsRow, 4, s, gc, pad(fsNames[i], 8), fsShort[i], st.Dim, "", w))
	}
	for _, h := range fsHint[f.fsRow] {
		out = append(out, "      "+st.Row.Render(trunc(h, w-7)))
	}
	return out
}

// fsHints — подсказки клавиш у файловой системы.
func (m model) fsHints() []theme.KeyHint {
	if m.layout.fsMenu {
		return []theme.KeyHint{{Key: "↑↓", Do: "move"}, {Key: "enter", Do: "choose"}, {Key: "e b", Do: "ext4 btrfs"}, {Key: "esc", Do: "close"}}
	}
	return []theme.KeyHint{{Key: "↑↓", Do: "move"}, {Key: "enter", Do: "choose"}, {Key: "← esc", Do: "space"}}
}
