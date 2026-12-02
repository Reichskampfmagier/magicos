package main

import (
	"encoding/xml"
	"os"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Каталог раскладок — из xkeyboard-config: тот же список, по которому
// sway собирает раскладку. Своего списка нет.
var catalogFiles = []string{
	"/usr/share/X11/xkb/rules/evdev.xml",
	"/usr/share/X11/xkb/rules/evdev.extras.xml", // редкие раскладки, например EurKEY
}

// layout — раскладка: код xkb (us, ru), вариант (dvorak, phonetic; пусто —
// основной), короткая подпись (en, ru) и полное имя (English (Dvorak)).
type layout struct {
	Layout, Variant string
	Short, Desc     string
}

// id — раскладка однозначно: «us» или «us(dvorak)».
func (l layout) id() string {
	if l.Variant == "" {
		return l.Layout
	}
	return l.Layout + "(" + l.Variant + ")"
}

// label — короткая подпись с заглавной, как в макете: «En».
func (l layout) label() string {
	s := l.Short
	if s == "" {
		s = l.Layout
	}
	r, n := utf8.DecodeRuneInString(s)
	return string(unicode.ToUpper(r)) + s[n:]
}

// xkbConfig — нужная часть evdev.xml.
type xkbConfig struct {
	Layouts []struct {
		Item     xkbItem `xml:"configItem"`
		Variants []struct {
			Item xkbItem `xml:"configItem"`
		} `xml:"variantList>variant"`
	} `xml:"layoutList>layout"`
}

type xkbItem struct {
	Name  string `xml:"name"`
	Short string `xml:"shortDescription"`
	Desc  string `xml:"description"`
}

// loadCatalog читает каталог раскладок. Файла extras может не быть.
func loadCatalog() ([]layout, error) {
	var all []layout
	for i, f := range catalogFiles {
		b, err := os.ReadFile(f)
		if err != nil {
			if i > 0 {
				continue
			}
			return nil, err
		}
		ls, err := parseCatalog(b)
		if err != nil {
			return nil, err
		}
		all = append(all, ls...)
	}
	return all, nil
}

// parseCatalog — раскладки и их варианты из XML xkeyboard-config.
// У варианта без своей короткой подписи — подпись раскладки.
func parseCatalog(b []byte) ([]layout, error) {
	var c xkbConfig
	if err := xml.Unmarshal(b, &c); err != nil {
		return nil, err
	}
	var out []layout
	for _, l := range c.Layouts {
		base := layout{Layout: l.Item.Name, Short: l.Item.Short, Desc: strings.TrimSpace(l.Item.Desc)}
		out = append(out, base)
		for _, v := range l.Variants {
			x := base
			x.Variant, x.Desc = v.Item.Name, strings.TrimSpace(v.Item.Desc)
			if v.Item.Short != "" {
				x.Short = v.Item.Short
			}
			out = append(out, x)
		}
	}
	return out, nil
}

// byDesc ищет раскладку по полному имени: так sway называет раскладки
// в get_inputs. Основная раскладка важнее варианта с тем же именем.
func byDesc(cat []layout, desc string) (layout, bool) {
	var found layout
	ok := false
	for _, l := range cat {
		if l.Desc != desc {
			continue
		}
		if l.Variant == "" {
			return l, true
		}
		if !ok {
			found, ok = l, true
		}
	}
	return found, ok
}

// byID ищет раскладку по коду и варианту.
func byID(cat []layout, name, variant string) (layout, bool) {
	for _, l := range cat {
		if l.Layout == name && l.Variant == variant {
			return l, true
		}
	}
	return layout{}, false
}

// matches — подходит ли раскладка под поиск: по имени, подписи или коду,
// без учёта регистра; слова поиска — в любом порядке.
func (l layout) matches(q string) bool {
	hay := strings.ToLower(l.Desc + " " + l.Short + " " + l.id())
	for _, w := range strings.Fields(strings.ToLower(q)) {
		if !strings.Contains(hay, w) {
			return false
		}
	}
	return true
}
