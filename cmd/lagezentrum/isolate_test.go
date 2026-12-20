package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

// command — набрать команду Neovim и Enter.
func (lv *live) command(c string) {
	lv.typ(txt(":" + c)...)
	lv.typ(tea.KeyPressMsg{Code: tea.KeyEnter})
}

// Neovim изолирован: свой init, swap, shada, история правок и системный
// буфер выключены, всё, что он пишет, — в .lagezentrum/nvim базы, файлы
// базы он не держит открытыми, рабочая папка — вне базы.
func TestNvimIsolation(t *testing.T) {
	lv := newLive(t, "текст\n", 90, 12)
	lv.pump("текст", screenHas("текст"))
	base, _ := realBase(lv.m.base)
	for code, want := range map[string]any{
		"return vim.o.swapfile":  false,
		"return vim.o.undofile":  false,
		"return vim.o.shada":     "",
		"return vim.o.clipboard": "",
	} {
		if got := lv.luaResult(code); got != want {
			t.Errorf("%s = %v, want %v", code, got, want)
		}
	}
	for _, what := range []string{"config", "data", "state", "cache"} {
		got, _ := lv.luaResult("return vim.fn.stdpath(...)", what).(string)
		if !strings.HasPrefix(got, base+NvimDir+"/") {
			t.Errorf("stdpath(%s) = %q — вне .lagezentrum/nvim", what, got)
		}
	}
	if got, _ := lv.luaResult("return vim.fn.tempname()").(string); !strings.HasPrefix(got, filepath.Join(lv.m.cwd, "tmp")+"/") {
		t.Errorf("tempname() = %q — не в служебной папке", got)
	}

	// Выключенные плагины: их файлы Neovim открывает, но сразу выходит —
	// ни команд, ни обработчиков чтения и записи.
	num := func(code string, args ...any) int64 {
		switch v := lv.luaResult(code, args...).(type) {
		case int64:
			return v
		case uint64:
			return int64(v)
		}
		return -1
	}
	for _, c := range []string{"Explore", "Man", "EditorConfigReload", "Tutor"} {
		if num("return vim.fn.exists(':' .. ...)", c) != 0 {
			t.Errorf("есть команда :%s", c)
		}
	}
	// Чтение и запись в обход файлов: только term:// самого Neovim.
	for _, ev := range []string{"BufReadCmd", "FileReadCmd", "SourceCmd", "SpellFileMissing"} {
		code := "local n = 0 for _, a in ipairs(vim.api.nvim_get_autocmds({event = ...})) do if a.group_name ~= 'nvim.terminal' then n = n + 1 end end return n"
		if n := num(code, ev); n != 0 {
			t.Errorf("обработчики %s: %d", ev, n)
		}
	}
	if rtp, _ := lv.luaResult("return vim.o.runtimepath").(string); strings.Contains(rtp, "/etc/xdg") || strings.Contains(rtp, "/site") {
		t.Errorf("runtimepath с чужими папками: %s", rtp)
	}

	pid := int(num("return vim.fn.getpid()"))
	if cwd, _ := os.Readlink(fmt.Sprintf("/proc/%d/cwd", pid)); strings.HasPrefix(cwd+"/", base) {
		t.Errorf("рабочая папка Neovim в базе: %s", cwd)
	}
	fds, _ := filepath.Glob(fmt.Sprintf("/proc/%d/fd/*", pid))
	for _, fd := range fds {
		if p, _ := os.Readlink(fd); strings.HasPrefix(p, base) {
			t.Errorf("Neovim держит открытым файл базы: %s", p)
		}
	}
}

// Запись только внутри базы: по полному пути снаружи, от «~», через
// ссылку в базе на папку снаружи — отказ словом, файла нет.
// Относительный путь — от корня базы. Внутри — запись целиком, части и дописывание.
func TestNvimWriteGuard(t *testing.T) {
	lv := newLive(t, "первая\nвторая\n", 90, 12)
	lv.pump("текст", screenHas("вторая"))
	base := lv.m.base
	outDir := t.TempDir()
	os.Symlink(outDir, filepath.Join(base, "link"))

	denied := map[string]string{
		"полный путь снаружи": filepath.Join(outDir, "x.md"),
		"от «~»":              "~/x.md",
		"ссылка наружу":       filepath.Join(base, "link", "y.md"),
	}
	for what, path := range denied {
		lv.command("w " + path)
		lv.pump(what, frameHas("write outside base"))
		lv.typ(esc)
		lv.settle()
	}
	home, _ := os.UserHomeDir()
	// Относительный путь — от корня базы: файл в базе, а не в рабочей
	// папке Neovim.
	lv.command("w rel.md")
	lv.pump("относительный — в базу", func(m model) bool {
		_, err := os.Stat(filepath.Join(m.base, "rel.md"))
		return err == nil
	})
	for _, p := range []string{filepath.Join(outDir, "x.md"), filepath.Join(home, "x.md"), filepath.Join(lv.m.cwd, "rel.md"), filepath.Join(outDir, "y.md")} {
		if _, err := os.Stat(p); err == nil {
			t.Errorf("записано вне базы: %s", p)
		}
	}
	lv.command("1w >> " + filepath.Join(outDir, "x.md"))
	lv.pump("дописывание снаружи", frameHas("write outside base"))
	lv.typ(esc)

	copyMD, part := filepath.Join(base, "copy.md"), filepath.Join(base, "part.md")
	lv.command("w " + copyMD)
	lv.command("1w " + part)
	lv.command("2w >> " + part)
	lv.settle()
	if data, _ := os.ReadFile(copyMD); string(data) != "первая\nвторая\n" {
		t.Errorf("copy.md: %q", data)
	}
	if data, _ := os.ReadFile(part); string(data) != "первая\nвторая\n" {
		t.Errorf("part.md: %q", data)
	}
}

// Оболочки нет: команды оболочки в командной строке — «shell disabled»,
// и ничего не выполняется; в обход командной строки (system()) — тоже
// нет. Обычные команды и :w! работают.
func TestNvimNoShell(t *testing.T) {
	lv := newLive(t, "первая\nвторая\n", 90, 12)
	lv.pump("текст", screenHas("вторая"))
	out := filepath.Join(t.TempDir(), "out")
	for _, c := range []string{
		"!touch " + out,
		"silent !touch " + out,
		"%!sort",
		"w !tee " + out,
		"r !echo x",
		"r!echo x",
		"terminal",
		"make",
	} {
		lv.command(c)
		lv.pump(c, frameHas("shell disabled"))
		lv.typ(esc)
		lv.settle()
	}
	// В обход командной строки: строка для оболочки — оболочки нет.
	// (Программа списком — system({...}) — запускается без оболочки: это
	// уже код на Lua, его не закрыть.)
	lv.luaResult("vim.fn.system('touch ' .. ...)", out)
	if _, err := os.Stat(out); err == nil {
		t.Fatal("system() выполнил команду")
	}
	lv.command(`exe "!touch ` + out + `"`)
	lv.settle()
	if _, err := os.Stat(out); err == nil {
		t.Fatal(":execute выполнил команду")
	}
	if got := rowText(lv.m.scr, 0); !strings.HasPrefix(got, "первая") {
		t.Errorf("текст изменился: %q", got)
	}
	// :w! — не оболочка: запись на месте.
	lv.command("w! " + filepath.Join(lv.m.base, "copy.md"))
	lv.settle()
	if data, _ := os.ReadFile(filepath.Join(lv.m.base, "copy.md")); string(data) != "первая\nвторая\n" {
		t.Errorf("copy.md: %q", data)
	}
}

// Без файла — «:» и :e новая.md: файл создаётся в базе (относительный
// путь — от корня базы, а не от рабочей папки Neovim), Lagezentrum
// показывает его, в write — сразу вставка, текст сохраняется в базу.
// Файл вне базы показывается полным путём.
func TestNvimNewFile(t *testing.T) {
	lv := newLive(t, "первая\n", 90, 12)
	lv.pump("текст", screenHas("первая"))
	lv.command("q")
	lv.pump("без файла", func(m model) bool { return m.file == "" && frameHas("no file")(m) })

	lv.typ(ctrlI) // write: без файла вставки нет
	lv.settle()
	if mode := lv.luaResult("return vim.fn.mode()"); mode != "n" {
		t.Fatalf("без файла в write: режим %v", mode)
	}
	lv.command("e папка/новая.md")
	lv.pump("новый файл открыт", func(m model) bool {
		return m.file == "папка/новая.md" && frameHas("папка/новая.md")(m)
	})
	lv.pump("вставка в новом файле", func(m model) bool { return m.scr.mode == "insert" })
	os.Mkdir(filepath.Join(lv.m.base, "папка"), 0o700)
	lv.typ(txt("новый текст")...)
	lv.pump("сохранено в базу", func(m model) bool {
		data, _ := os.ReadFile(filepath.Join(m.base, "папка", "новая.md"))
		return string(data) == "новый текст\n"
	})
	if _, err := os.Stat(filepath.Join(lv.m.cwd, "папка")); err == nil {
		t.Error("файл создан в рабочей папке Neovim")
	}

	lv.typ(ctrlI)
	outside := filepath.Join(t.TempDir(), "снаружи.md")
	os.WriteFile(outside, []byte("x\n"), 0o600)
	lv.command("e " + outside)
	lv.pump("файл вне базы", func(m model) bool { return m.file == outside })
}
