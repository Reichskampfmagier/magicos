package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// opsBase — база с заметкой, папкой и ссылкой на папку снаружи.
func opsBase(t *testing.T) (base, outside string) {
	t.Helper()
	base = filepath.Join(t.TempDir(), "база")
	outside = t.TempDir()
	os.MkdirAll(filepath.Join(base, MarkerDir), 0o700)
	os.MkdirAll(filepath.Join(base, "Папка", "Вложенная"), 0o700)
	os.WriteFile(filepath.Join(base, "заметка.md"), []byte("текст\n"), 0o600)
	os.WriteFile(filepath.Join(base, "Папка", "внутри.md"), []byte("внутри\n"), 0o600)
	os.WriteFile(filepath.Join(outside, "чужой.md"), []byte("снаружи\n"), 0o600)
	os.Symlink(outside, filepath.Join(base, "наружу"))
	return base, outside
}

func has(t *testing.T, p string) bool {
	t.Helper()
	_, err := os.Lstat(p)
	return err == nil
}

// Корзина — в базе: файл и папка уходят в .lagezentrum/trash, сведения —
// путь от корня базы; совпавшее имя получает номер; возврат — на место.
func TestTrashInBase(t *testing.T) {
	base, _ := opsBase(t)
	name, err := trashItem(base, "заметка.md")
	if err != nil || name != "заметка.md" {
		t.Fatalf("в корзину: %q %v", name, err)
	}
	files := filepath.Join(base, TrashDir, "files")
	if has(t, filepath.Join(base, "заметка.md")) || !has(t, filepath.Join(files, "заметка.md")) {
		t.Fatal("файл не в корзине базы")
	}
	info, _ := os.ReadFile(filepath.Join(base, TrashDir, "info", "заметка.md.trashinfo"))
	if !strings.Contains(string(info), "Path=%D0%B7%D0%B0%D0%BC%D0%B5%D1%82%D0%BA%D0%B0.md\n") {
		t.Errorf("сведения: %s", info)
	}
	os.WriteFile(filepath.Join(base, "заметка.md"), []byte("вторая\n"), 0o600)
	if name, _ := trashItem(base, "заметка.md"); name != "заметка 2.md" {
		t.Errorf("второе имя: %q", name)
	}
	if name, err := trashItem(base, "Папка"); err != nil || !has(t, filepath.Join(files, name, "внутри.md")) {
		t.Fatalf("папка: %q %v", name, err)
	}
	if err := restoreItem(base, "Папка", "Папка"); err != nil || !has(t, filepath.Join(base, "Папка", "внутри.md")) {
		t.Fatalf("возврат папки: %v", err)
	}
	// Место занято — возврат отказывает, ничего не перезаписано.
	os.WriteFile(filepath.Join(base, "заметка.md"), []byte("новая\n"), 0o600)
	if err := restoreItem(base, "заметка.md", "заметка.md"); !errors.Is(err, errExists) {
		t.Fatalf("поверх: %v", err)
	}
	if data, _ := os.ReadFile(filepath.Join(base, "заметка.md")); string(data) != "новая\n" {
		t.Fatal("перезаписано")
	}
	// Папки, где лежал файл, больше нет — создаётся.
	trashItem(base, "Папка/внутри.md")
	os.RemoveAll(filepath.Join(base, "Папка"))
	if err := restoreItem(base, "внутри.md", "Папка/внутри.md"); err != nil || !has(t, filepath.Join(base, "Папка", "внутри.md")) {
		t.Fatalf("без папки: %v", err)
	}
	// Общей корзины нет.
	home, _ := os.UserHomeDir()
	if has(t, filepath.Join(home, ".local", "share", "Trash")) {
		t.Error("появилась ~/.local/share/Trash")
	}
}

// Удаление и перенос никогда не трогают ничего вне базы: пути за базу,
// служебная папка, ссылка на папку снаружи — отказ; сама ссылка уходит в
// корзину как ссылка, то, на что она вела, — на месте.
func TestOpsStayInBase(t *testing.T) {
	base, outside := opsBase(t)
	for _, rel := range []string{"../x", "/etc/passwd", "", ".", MarkerDir, MarkerDir + "/journal.json", "наружу/чужой.md", "Папка/../../x"} {
		if _, err := trashItem(base, rel); err == nil {
			t.Errorf("в корзину %q: без отказа", rel)
		}
	}
	for _, mv := range [][2]string{{"наружу/чужой.md", "чужой.md"}, {"заметка.md", "наружу/заметка.md"}, {"заметка.md", "../заметка.md"}, {"заметка.md", MarkerDir + "/x.md"}} {
		if err := moveIn(base, mv[0], mv[1]); err == nil {
			t.Errorf("перенос %q → %q: без отказа", mv[0], mv[1])
		}
	}
	if err := moveIn(base, "Папка", "Папка/Вложенная/Папка"); err == nil {
		t.Error("папка в саму себя")
	}
	if err := restoreItem(base, "../../x", "x"); err == nil {
		t.Error("имя корзины за её пределами")
	}
	if err := restoreItem(base, "x", "наружу/x"); err == nil {
		t.Error("возврат наружу")
	}
	if name, err := trashItem(base, "наружу"); err != nil || !has(t, filepath.Join(base, TrashDir, "files", name)) {
		t.Fatalf("ссылка в корзину: %v", err)
	}
	if data, _ := os.ReadFile(filepath.Join(outside, "чужой.md")); string(data) != "снаружи\n" {
		t.Fatal("тронут файл снаружи")
	}
	if !has(t, filepath.Join(base, "заметка.md")) || !has(t, filepath.Join(base, "Папка", "внутри.md")) {
		t.Fatal("отказ что-то сдвинул")
	}
	// Перенос не перезаписывает.
	os.WriteFile(filepath.Join(base, "Папка", "заметка.md"), []byte("там\n"), 0o600)
	if err := moveIn(base, "заметка.md", "Папка/заметка.md"); !errors.Is(err, errExists) {
		t.Fatalf("поверх: %v", err)
	}
	if data, _ := os.ReadFile(filepath.Join(base, "Папка", "заметка.md")); string(data) != "там\n" {
		t.Fatal("перезаписано")
	}
}

// Журнал: каждое действие отменяется, по шагам с конца; созданное при
// отмене удаляется, только пока пустое; изменившийся мир — отказ словом, запись
// остаётся; журнал переживает перезапуск (он в файле); старые записи
// забываются.
func TestJournalUndo(t *testing.T) {
	base, _ := opsBase(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	// Создание.
	os.WriteFile(filepath.Join(base, "новая.md"), nil, 0o600)
	must(journalPush(base, step{Op: opCreate, To: "новая.md"}))
	// Переименование.
	must(moveIn(base, "заметка.md", "имя.md"))
	must(journalPush(base, step{Op: opMove, From: "заметка.md", To: "имя.md"}))
	// Удаление двух — одно действие.
	n1, err := trashItem(base, "имя.md")
	must(err)
	n2, err := trashItem(base, "Папка")
	must(err)
	must(journalPush(base, step{Op: opTrash, From: "имя.md", Trash: n1}, step{Op: opTrash, From: "Папка", Trash: n2}))

	if j, _ := loadJournal(base); len(j.Records) != 3 {
		t.Fatalf("записей %d", len(j.Records))
	}
	done, err := journalUndo(base)
	must(err)
	if len(done) != 2 || !has(t, filepath.Join(base, "имя.md")) || !has(t, filepath.Join(base, "Папка", "внутри.md")) {
		t.Fatalf("удаление не отменено: %v", done)
	}
	_, err = journalUndo(base)
	must(err)
	if !has(t, filepath.Join(base, "заметка.md")) || has(t, filepath.Join(base, "имя.md")) {
		t.Fatal("переименование не отменено")
	}
	// Мир изменился: на месте «новой» — другая папка с тем же именем в
	// корзине не мешает, но файла нет — отказ, запись остаётся.
	os.Rename(filepath.Join(base, "новая.md"), filepath.Join(base, "ушла.md"))
	if _, err := journalUndo(base); err == nil {
		t.Fatal("отмена без файла")
	}
	if j, _ := loadJournal(base); len(j.Records) != 1 {
		t.Fatal("запись пропала после отказа")
	}
	os.Rename(filepath.Join(base, "ушла.md"), filepath.Join(base, "новая.md"))
	// Созданное и уже не пустое — не удаляется.
	os.WriteFile(filepath.Join(base, "новая.md"), []byte("написано\n"), 0o600)
	if _, err := journalUndo(base); err == nil || !has(t, filepath.Join(base, "новая.md")) {
		t.Fatalf("непустое удалено: %v", err)
	}
	os.WriteFile(filepath.Join(base, "новая.md"), nil, 0o600)
	_, err = journalUndo(base)
	must(err)
	if has(t, filepath.Join(base, "новая.md")) || has(t, filepath.Join(base, TrashDir, "files", "новая.md")) {
		t.Fatal("пустое созданное не удалено или попало в корзину")
	}
	if _, err := journalUndo(base); !errors.Is(err, errNothingToUndo) {
		t.Fatalf("пустой журнал: %v", err)
	}
	for i := range JournalMax + 5 {
		must(journalPush(base, step{Op: opCreate, To: strings.Repeat("x", i%3+1)}))
	}
	if j, _ := loadJournal(base); len(j.Records) != JournalMax {
		t.Fatalf("записей %d", len(j.Records))
	}
	if info, _ := os.Stat(filepath.Join(base, JournalFile)); info.Mode().Perm() != 0o600 {
		t.Errorf("права журнала %v", info.Mode())
	}
}

// trashed — сколько файлов в корзине базы (files и info).
func trashed(t *testing.T, base string) (files, info int) {
	t.Helper()
	f, _ := os.ReadDir(filepath.Join(base, TrashDir, "files"))
	i, _ := os.ReadDir(filepath.Join(base, TrashDir, "info"))
	return len(f), len(i)
}

// deleteAction — удалить файлы одним действием (как сделает дерево).
func deleteAction(t *testing.T, base string, names ...string) {
	t.Helper()
	var steps []step
	for _, n := range names {
		os.WriteFile(filepath.Join(base, n), []byte(n), 0o600)
		tn, err := trashItem(base, n)
		if err != nil {
			t.Fatal(err)
		}
		steps = append(steps, step{Op: opTrash, From: n, Trash: tn})
	}
	if err := journalPush(base, steps...); err != nil {
		t.Fatal(err)
	}
}

// Корзина хранит только то, что есть в журнале: 101-е удаление стирает
// насовсем первое; по пять файлов за действие — уходят пятёрками, когда
// их 500 с лишним; отменённое и выпавшее из журнала в корзине не
// остаётся; битый журнал корзину не чистит.
func TestTrashFollowsJournal(t *testing.T) {
	base, _ := opsBase(t)
	for i := range JournalMax {
		deleteAction(t, base, fmt.Sprintf("ф%03d.md", i))
	}
	if f, i := trashed(t, base); f != JournalMax || i != JournalMax {
		t.Fatalf("после %d: %d/%d", JournalMax, f, i)
	}
	deleteAction(t, base, "ф100.md")
	if f, _ := trashed(t, base); f != JournalMax || has(t, filepath.Join(base, TrashDir, "files", "ф000.md")) || !has(t, filepath.Join(base, TrashDir, "files", "ф001.md")) {
		t.Fatalf("101-е: первое не стёрто (%d)", f)
	}

	b5, _ := opsBase(t)
	for a := range JournalMax {
		var names []string
		for k := range 5 {
			names = append(names, fmt.Sprintf("п%03d-%d.md", a, k))
		}
		deleteAction(t, b5, names...)
	}
	if f, _ := trashed(t, b5); f != 5*JournalMax {
		t.Fatalf("по пять: %d", f)
	}
	deleteAction(t, b5, "ещё1.md", "ещё2.md", "ещё3.md", "ещё4.md", "ещё5.md")
	if f, _ := trashed(t, b5); f != 5*JournalMax || has(t, filepath.Join(b5, TrashDir, "files", "п000-3.md")) || !has(t, filepath.Join(b5, TrashDir, "files", "п001-0.md")) {
		t.Fatalf("пятёрка не ушла целиком: %d", f)
	}

	// Отменённое — из корзины вернулось, лишнего в ней нет.
	if _, err := journalUndo(b5); err != nil {
		t.Fatal(err)
	}
	if f, i := trashed(t, b5); f != 5*(JournalMax-1) || i != f || !has(t, filepath.Join(b5, "ещё3.md")) {
		t.Fatalf("после отмены: %d/%d", f, i)
	}

	// Чужое в корзине (журнал о нём не знает) — стирается при следующем
	// действии; битый журнал — корзина не трогается.
	os.WriteFile(filepath.Join(b5, TrashDir, "files", "сирота.md"), nil, 0o600)
	os.WriteFile(filepath.Join(b5, JournalFile), []byte("{битый"), 0o600)
	deleteAction(t, b5, "после.md")
	if !has(t, filepath.Join(b5, TrashDir, "files", "сирота.md")) || !has(t, filepath.Join(b5, TrashDir, "files", "п050-0.md")) {
		t.Fatal("битый журнал почистил корзину")
	}
	deleteAction(t, b5, "ещё.md")
	if has(t, filepath.Join(b5, TrashDir, "files", "сирота.md")) || has(t, filepath.Join(b5, TrashDir, "files", "п050-0.md")) || !has(t, filepath.Join(b5, TrashDir, "files", "после.md")) {
		t.Fatal("корзина не сверилась с журналом")
	}
}
