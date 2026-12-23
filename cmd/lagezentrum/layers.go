package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
)

// Слои: файл, приклеенный к другому файлу, как слой в Photoshop. Слои
// файла X лежат в папке-спутнике X.layers рядом с ним (2026-05-08.brht и
// 2026-05-08.brht.layers/): структура видна и без Lagezentrum. Слоем и
// родителем бывают только заметки и журналы, уровень вложения один.
// В дереве папка-спутник не видна, её файлы стоят под родителем, всегда
// раскрытые, сдвинутые вправо и чуть тусклее. Папка-спутник без родителя —
// обычная папка.

// LayersExt — окончание папки-спутника.
const LayersExt = ".layers"

// layerable — может быть слоем и родителем: заметка или журнал.
func layerable(e entry) bool { return !e.dir && (e.kind == kindNote || e.kind == kindText) }

// companions — какие папки списка — спутники файлов того же списка (имя
// папки — без LayersExt).
func companions(list []entry) map[string]bool {
	files := map[string]bool{}
	for _, e := range list {
		if layerable(e) {
			files[e.name] = true
		}
	}
	out := map[string]bool{}
	for _, e := range list {
		if e.dir && strings.HasSuffix(e.name, LayersExt) && files[strings.TrimSuffix(e.name, LayersExt)] {
			out[e.name] = true
		}
	}
	return out
}

// layerParent — родитель слоя p (от корня базы): файл, чья папка-спутник
// держит p.
func layerParent(p string) string { return strings.TrimSuffix(filepath.Dir(p), LayersExt) }

// layerName — имя может быть слоем и родителем (заметка или журнал).
func layerName(p string) bool {
	l := strings.ToLower(p)
	return strings.HasSuffix(l, ".md") || strings.HasSuffix(l, ".brht")
}

// hasLayers — у файла rel (от корня базы) есть папка-спутник.
func hasLayers(base, rel string) bool {
	if !layerName(rel) {
		return false
	}
	st, err := os.Lstat(filepath.Join(base, rel+LayersExt))
	return err == nil && st.IsDir()
}

// moveWithLayers — перенести или переименовать from в to, а его слои — следом
// (одно действие: в журнале два шага). Слои не переехали — файл
// возвращается на место.
func moveWithLayers(base, from, to string) ([]step, [][2]string, error) {
	layers := hasLayers(base, from)
	if layers {
		if _, err := os.Lstat(filepath.Join(base, to+LayersExt)); err == nil {
			return nil, nil, fmt.Errorf("%s: %w", filepath.Base(to)+LayersExt, errExists)
		}
	}
	if err := moveIn(base, from, to); err != nil {
		return nil, nil, err
	}
	steps, moves := []step{{Op: opMove, From: from, To: to}}, [][2]string{{from, to}}
	if layers {
		if err := moveIn(base, from+LayersExt, to+LayersExt); err != nil {
			moveIn(base, to, from)
			return nil, nil, err
		}
		steps = append(steps, step{Op: opMove, From: from + LayersExt, To: to + LayersExt})
		moves = append(moves, [2]string{from + LayersExt, to + LayersExt})
	}
	return steps, moves, nil
}

// trashWithLayers — убрать rel в корзину вместе со слоями. Слои не ушли —
// файл возвращается.
func trashWithLayers(base, rel string) ([]step, []string, error) {
	layers := hasLayers(base, rel)
	name, err := trashItem(base, rel)
	if err != nil {
		return nil, nil, err
	}
	steps, gone := []step{{Op: opTrash, From: rel, Trash: name}}, []string{rel}
	if layers {
		lname, err := trashItem(base, rel+LayersExt)
		if err != nil {
			restoreItem(base, name, rel)
			return nil, nil, err
		}
		steps = append(steps, step{Op: opTrash, From: rel + LayersExt, Trash: lname})
		gone = append(gone, rel+LayersExt)
	}
	return steps, gone, nil
}

// layerDir — rel лежит в папке-спутнике: её путь, иначе "".
func layerDir(rel string) string {
	if d := parentOf(rel); strings.HasSuffix(d, LayersExt) {
		return d
	}
	return ""
}

// ensureLayerDir — кладут в папку-спутник, а её нет (слой первый или
// отмена возвращает последний): создать.
func ensureLayerDir(base, rel string) error {
	if d := layerDir(rel); d != "" {
		return mkdirIn(base, d)
	}
	return nil
}

// pruneLayers — пустые папки-спутники, откуда ушли paths, удаляются сами.
func pruneLayers(base string, paths []string) {
	for _, p := range paths {
		d := layerDir(p)
		if d == "" || !layerName(strings.TrimSuffix(d, LayersExt)) {
			continue
		}
		if full, err := basePath(base, d); err == nil {
			os.Remove(full) // не пустая — не удалится
		}
	}
}

var errHasLayers = errors.New("has layers")

// nestOp — вложить from слоями в файл parent (Alt при перетаскивании).
func (m model) nestOp(from []string, parent string) (model, tea.Cmd) {
	dir := parent + LayersExt
	from = slices.DeleteFunc(slices.Clone(from), func(f string) bool { return parentOf(f) == dir }) // уже его слой
	return m.eachOp(from, func(base, f string) ([]step, [][2]string, []string, error) {
		if hasLayers(base, f) {
			return nil, nil, nil, fmt.Errorf("%s: %w", filepath.Base(f), errHasLayers)
		}
		to := filepath.Join(dir, filepath.Base(f))
		if err := moveIn(base, f, to); err != nil {
			return nil, nil, nil, err
		}
		return []step{{Op: opMove, From: f, To: to}}, [][2]string{{f, to}}, nil, nil
	}, treeOpMsg{})
}

// nestAt — во что вложить from, если отпустить с Alt над строкой drop: в
// файл под мышью, над слоем — в его родителя; ok — можно: слоем и
// родителем бывают только заметки и журналы, а сам в себя файл не ложится.
func (m model) nestAt(from []string, drop int) (parent string, ok bool) {
	r := m.tree.rows[drop]
	parent = r.path
	if r.layer {
		parent = layerParent(r.path)
	}
	for _, f := range from {
		i := slices.IndexFunc(m.tree.rows, func(r treeRow) bool { return r.path == f })
		if i < 0 || !layerable(m.tree.rows[i].e) || f == parent {
			return parent, false
		}
	}
	return parent, !r.e.dir && layerName(parent)
}

// treeNest — отпустили с Alt над строкой drop: вложить from.
func (m model) treeNest(from []string, drop int) (model, tea.Cmd) {
	parent, ok := m.nestAt(from, drop)
	switch {
	case slices.Contains(from, parent):
		return m, nil
	case !ok:
		m.err = "notes and journals only"
		return m, nil
	}
	return m.nestOp(from, parent)
}
