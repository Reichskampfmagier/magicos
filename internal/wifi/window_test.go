package wifi

import (
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"magicos/internal/theme"
)

// windowSize — размер окна в знаках из службы окна (initial_window_width
// и initial_window_height).
func windowSize(t *testing.T) (w, h int) {
	t.Helper()
	b, err := os.ReadFile("../../dist/systemd/user/" + WindowUnit)
	if err != nil {
		t.Fatal(err)
	}
	num := func(key string) int {
		m := regexp.MustCompile(key + `=(\d+)c`).FindSubmatch(b)
		if m == nil {
			t.Fatalf("%s not found in %s", key, WindowUnit)
		}
		n, _ := strconv.Atoi(string(m[1]))
		return n
	}
	return num("initial_window_width"), num("initial_window_height")
}

// windowMapCols — самая широкая карта, под которую рассчитано окно: знак
// в 2.4 раза выше своей ширины (у обычных моноширинных шрифтов — 2…2.3).
const windowMapCols = 44

// Окно ровно заполнено рамкой; рядом со списком влезает карта, под линией
// с вкладками — карта и подпись под ней.
func TestWindowFits(t *testing.T) {
	ww, wh := windowSize(t)
	if c := ww - WindowMargin; c < blockW+mapGap+windowMapCols {
		t.Errorf("content %d columns < list %d + map %d", c, blockW, mapGap+windowMapCols)
	}
	m := loaded(&fake{}, snap("connected"))
	m.window, m.width, m.height = true, ww, wh
	if n := m.visibleRows(); n < mapRows+1 {
		t.Errorf("%d list rows < map %d + credit", n, mapRows)
	}
	s := derive(snap("connected"), nil)
	for _, mc := range []mapCell{{}, {cols: windowMapCols}} {
		in := listInput{s: s, rows: m.rows(), visible: m.visibleRows(), cursor: 0, tab: tabAvailable}
		if mc.cols > 0 {
			in.tab = tabVPN
		}
		out := render(screen{st: theme.New(true), now: time.UnixMilli(0), s: s, width: ww, height: wh,
			window: true, list: in, mc: mc, hints: m.hints()})
		lines := strings.Split(out, "\n")
		if len(lines) != wh {
			t.Errorf("map %d: %d rows, want %d", mc.cols, len(lines), wh)
		}
		for i, l := range lines {
			if w := ansi.StringWidth(l); w != ww {
				t.Errorf("map %d: line %d is %d wide, want %d: %q", mc.cols, i, w, ww, ansi.Strip(l))
			}
		}
		if mc.cols > 0 && !strings.Contains(out, mapCredit) {
			t.Error("no map credit")
		}
	}
}
