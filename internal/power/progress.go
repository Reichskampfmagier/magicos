package power

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Ход обновления по выводу pacman в журнале. Без терминала pacman не
// рисует полосы, а печатает строку на шаг:
//
//	:: Synchronizing package databases...
//	:: Starting full system upgrade...
//	Package (786)    Old Version   New Version   …      ← VerbosePkgLists:
//	core/linux       7.3.5-1       7.3.6-1       …        таблица
//	Packages (3) 7zip-26.06-1  linux-7.3.6-1  …        ← без него: строкой
//	Total Download Size:   412.00 MiB
//	:: Retrieving packages...
//	 linux-7.3.6-1-x86_64 downloading...
//	checking keyring...
//	:: Running pre-transaction hooks...
//	(1/3) Removing initramfs...
//	:: Processing package changes...
//	upgrading linux...
//	:: Running post-transaction hooks...
//	( 1/38) Generating the configured locale...
//	error: failed to commit transaction (conflicting files)
//
// Хуки печатают и своё (предупреждения, цвета) — это не ход обновления, и
// в Last не попадает.

// Stage — этап обновления.
type Stage int

const (
	StageSync     Stage = iota // базы пакетов
	StagePackages              // что обновлять
	StageDownload              // загрузка пакетов
	StageInstall               // проверка и установка
	StageHooks                 // хуки после установки
	StageDone                  // всё сделано (или делать нечего)
)

// Stages — этапы по порядку (без StageDone).
var Stages = []Stage{StageSync, StagePackages, StageDownload, StageInstall, StageHooks}

// Name — имя этапа.
func (s Stage) Name() string {
	return [...]string{"sync", "packages", "download", "install", "hooks", "done"}[s]
}

// Progress — где обновление сейчас.
type Progress struct {
	Stage    Stage
	Packages int      // сколько пакетов обновляется; 0 — ещё не известно
	Names    []string // их имена (из списка перед загрузкой)
	Size     string   // сколько качать: «412.00 MiB»
	Got      int      // сколько пакетов скачано
	Done     int      // шаг установки или хука из Total
	Total    int
	Doing    string // что именно: пакет, проверка, хук
	Err      string // последняя ошибка pacman; "" — не было
	Last     string // последняя строка хода обновления (без вывода хуков)
}

var (
	step     = regexp.MustCompile(`^\(\s*(\d+)/(\d+)\) (.+)$`)
	pkgShort = regexp.MustCompile(`^Packages \((\d+)\)\s*(.*)$`)
	pkgTable = regexp.MustCompile(`^Package \((\d+)\)\s`)
	change   = regexp.MustCompile(`^(upgrading|installing|reinstalling|downgrading|removing) (\S+?)\.\.\.$`)
	colors   = regexp.MustCompile(`\x1b?\[[0-9;]*m`)
)

// ParseProgress — ход обновления по строкам вывода, от старых к новым.
func ParseProgress(lines []string) Progress {
	var p Progress
	table := false // идут строки таблицы пакетов
	for _, raw := range lines {
		l := strings.TrimSpace(colors.ReplaceAllString(raw, ""))
		if table {
			if l == "" || strings.HasPrefix(l, "Total ") {
				table = false
			} else {
				name := strings.Fields(l)[0]
				if _, n, ok := strings.Cut(name, "/"); ok {
					name = n
				}
				p.Names = append(p.Names, name)
				continue
			}
		}
		if l == "" {
			continue
		}
		known := true // строка хода обновления, а не вывод хука
		switch {
		case strings.HasPrefix(l, "error:"):
			p.Err = strings.TrimSpace(strings.TrimPrefix(l, "error:"))
		case strings.HasPrefix(l, ":: Synchronizing"):
			p.Stage = StageSync
		case strings.HasPrefix(l, ":: Starting"):
			p.Stage = StagePackages
		case strings.HasPrefix(l, ":: Retrieving"):
			p.Stage = StageDownload
		case strings.HasPrefix(l, ":: Running pre-transaction"):
			p.Stage, p.Done, p.Total, p.Doing = StageInstall, 0, 0, ""
		case strings.HasPrefix(l, ":: Processing"):
			p.Stage, p.Done, p.Total, p.Doing = StageInstall, 0, p.Packages, ""
		case strings.HasPrefix(l, ":: Running post-transaction"):
			p.Stage, p.Done, p.Total, p.Doing = StageHooks, 0, 0, ""
		case l == "there is nothing to do":
			p.Stage = StageDone
		case pkgTable.MatchString(l):
			p.Packages, _ = strconv.Atoi(pkgTable.FindStringSubmatch(l)[1])
			table = true
		case pkgShort.MatchString(l):
			m := pkgShort.FindStringSubmatch(l)
			p.Packages, _ = strconv.Atoi(m[1])
			for _, f := range strings.Fields(m[2]) {
				p.Names = append(p.Names, stripVersion(f))
			}
		case strings.HasPrefix(l, "Total Download Size:"):
			p.Size = strings.TrimSpace(strings.TrimPrefix(l, "Total Download Size:"))
		case p.Stage == StageDownload && strings.HasSuffix(l, " downloading..."):
			p.Got++
		case strings.HasPrefix(l, "checking "):
			p.Stage, p.Doing = StageInstall, phrase(l)
		case change.MatchString(l):
			// Установка без терминала — строка на пакет, без счёта.
			p.Done++
			p.Total = max(p.Total, p.Packages, p.Done)
			p.Doing = change.FindStringSubmatch(l)[2]
		case step.MatchString(l):
			m := step.FindStringSubmatch(l)
			if p.Stage < StageInstall {
				p.Stage = StageInstall // проверки перед установкой
			}
			p.Done, _ = strconv.Atoi(m[1])
			p.Total, _ = strconv.Atoi(m[2])
			p.Doing = phrase(m[3])
			if im := change.FindStringSubmatch(m[3] + "..."); im != nil {
				p.Doing = im[2]
			}
		case strings.HasPrefix(l, ":: "):
		default:
			known = false
		}
		if known {
			p.Last = l
		}
	}
	return p
}

// stripVersion — имя пакета без версии: «linux-7.3.6.arch1-1» → «linux».
func stripVersion(s string) string {
	for range 2 {
		if i := strings.LastIndexByte(s, '-'); i > 0 {
			s = s[:i]
		}
	}
	return s
}

// Updates — что обновляется, по списку пакетов pacman; kernels — имена
// пакетов ядер.
func (p Progress) Updates(kernels []string) Updates {
	u := Updates{Count: p.Packages}
	for _, n := range p.Names {
		if slices.Contains(kernels, n) {
			u.Kernels = append(u.Kernels, n)
		}
	}
	return u
}

// phrase — строка pacman подписью: без многоточия, со строчной буквы.
func phrase(s string) string {
	s = strings.TrimRight(strings.TrimSpace(s), ".…")
	if s == "" {
		return s
	}
	return strings.ToLower(s[:1]) + s[1:]
}
