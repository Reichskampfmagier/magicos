// Package layouts — раскладки клавиатуры MagicOS: каталог xkeyboard-config,
// поиск раскладки и строки списка. Общее у layouttool и установщика.
package layouts

import (
	"encoding/xml"
	"os"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Каталог раскладок — из xkeyboard-config: тот же список, по которому
// sway собирает раскладку. Своего списка нет.
var CatalogFiles = []string{
	"/usr/share/X11/xkb/rules/evdev.xml",
	"/usr/share/X11/xkb/rules/evdev.extras.xml", // редкие раскладки, например EurKEY
}

// Layout — раскладка: код xkb (us, ru), вариант (dvorak, phonetic; пусто —
// основной), короткая подпись (en, ru) и полное имя (English (Dvorak)).
type Layout struct {
	Layout, Variant string
	Short, Desc     string
}

// ID — раскладка однозначно: «us» или «us(dvorak)».
func (l Layout) ID() string {
	if l.Variant == "" {
		return l.Layout
	}
	return l.Layout + "(" + l.Variant + ")"
}

// Label — короткая подпись с заглавной, как в макете: «En».
func (l Layout) Label() string {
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

// LoadCatalog читает каталог раскладок. Файла extras может не быть.
func LoadCatalog() ([]Layout, error) {
	var all []Layout
	for i, f := range CatalogFiles {
		b, err := os.ReadFile(f)
		if err != nil {
			if i > 0 {
				continue
			}
			return nil, err
		}
		ls, err := ParseCatalog(b)
		if err != nil {
			return nil, err
		}
		all = append(all, ls...)
	}
	return all, nil
}

// ParseCatalog — раскладки и их варианты из XML xkeyboard-config.
// У варианта без своей короткой подписи — подпись раскладки.
func ParseCatalog(b []byte) ([]Layout, error) {
	var c xkbConfig
	if err := xml.Unmarshal(b, &c); err != nil {
		return nil, err
	}
	var out []Layout
	for _, l := range c.Layouts {
		base := Layout{Layout: l.Item.Name, Short: l.Item.Short, Desc: strings.TrimSpace(l.Item.Desc)}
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

// ByDesc ищет раскладку по полному имени: так sway называет раскладки
// в get_inputs. Основная раскладка важнее варианта с тем же именем.
func ByDesc(cat []Layout, desc string) (Layout, bool) {
	var found Layout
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

// ByID ищет раскладку по коду и варианту.
func ByID(cat []Layout, name, variant string) (Layout, bool) {
	for _, l := range cat {
		if l.Layout == name && l.Variant == variant {
			return l, true
		}
	}
	return Layout{}, false
}

// Matches — подходит ли раскладка под поиск: по имени, подписи или коду,
// без учёта регистра; слова поиска — в любом порядке.
func (l Layout) Matches(q string) bool {
	hay := strings.ToLower(l.Desc + " " + l.Short + " " + l.ID())
	for _, w := range strings.Fields(strings.ToLower(q)) {
		if !strings.Contains(hay, w) {
			return false
		}
	}
	return true
}
