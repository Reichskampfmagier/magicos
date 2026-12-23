package main

import (
	"embed"
	"encoding/xml"
	"fmt"
	"math"
	"strconv"
	"strings"

	"magicos/internal/theme"
)

// Типы файлов базы: окончание, значок (icons/*.svg автора) и пункт меню
// создания. Bericht, суперфайл и доска пока заглушки: обычные текстовые
// файлы, их поведение — отдельными планами.

// fileType — тип файла.
type fileType struct {
	kind   kind
	name   string // и пункт меню создания
	letter string // его буква
	ext    string
	mark   mark // значок в дереве
}

var fileTypes = []fileType{
	{kindNote, "note", "n", ".md", markNote},
	{kindText, "bericht", "b", ".brht", markBericht},
	{kindSuper, "superfile", "s", ".super", markSuper},
	{kindBoard, "board", "o", ".board", markBoard},
}

// typeOf — тип файла по имени; ok — он известен.
func typeOf(name string) (fileType, bool) {
	l := strings.ToLower(name)
	for _, t := range fileTypes {
		if strings.HasSuffix(l, t.ext) {
			return t, true
		}
	}
	return fileType{}, false
}

// typeNamed — тип по названию пункта меню; ok — есть (папка — не тип).
func typeNamed(name string) (fileType, bool) {
	for _, t := range fileTypes {
		if t.name == name {
			return t, true
		}
	}
	return fileType{}, false
}

//go:embed icons/*.svg
var iconFiles embed.FS

var icons = loadIcons()

// loadIcons — значки типов. Файлы вшиты в программу, поэтому негодный —
// ошибка сборки: его ловит тест, а здесь — сразу стоп.
func loadIcons() map[mark]theme.Icon {
	out := map[mark]theme.Icon{}
	for _, t := range fileTypes {
		data, err := iconFiles.ReadFile("icons/" + t.name + ".svg")
		if err == nil {
			out[t.mark], err = parseIcon(data)
		}
		if err != nil {
			panic(fmt.Sprintf("icon %s: %v", t.name, err))
		}
	}
	return out
}

// parseIcon — значок из SVG: квадратный viewBox от нуля, толщина линии и
// контур (M, L, C, Z — абсолютные).
func parseIcon(data []byte) (theme.Icon, error) {
	var svg struct {
		ViewBox string `xml:"viewBox,attr"`
		Stroke  string `xml:"stroke-width,attr"`
		Paths   []struct {
			D string `xml:"d,attr"`
		} `xml:"path"`
	}
	ic := theme.Icon{Straight: true}
	if err := xml.Unmarshal(data, &svg); err != nil {
		return ic, err
	}
	var x, y, h float64
	if _, err := fmt.Sscan(svg.ViewBox, &x, &y, &ic.Box, &h); err != nil || x != 0 || y != 0 || ic.Box <= 0 || ic.Box != h {
		return ic, fmt.Errorf("viewBox %q", svg.ViewBox)
	}
	var err error
	if ic.Stroke, err = strconv.ParseFloat(svg.Stroke, 64); err != nil {
		return ic, err
	}
	for _, p := range svg.Paths {
		if err := iconPath(&ic, p.D); err != nil {
			return ic, err
		}
	}
	if len(ic.Lines) == 0 {
		return ic, fmt.Errorf("no lines")
	}
	return ic, nil
}

// iconPath — ломаные контура d — в ic.
func iconPath(ic *theme.Icon, d string) error {
	toks := numRe.FindAllString(d, -1)
	var line [][2]float64
	flush := func() {
		if len(line) > 1 {
			ic.Lines = append(ic.Lines, line)
		}
		line = nil
	}
	cmd := ""
	for i := 0; i < len(toks); {
		if c := toks[i]; strings.ContainsAny(c[:1], "MLCZ") {
			cmd = c
			i++
			if cmd == "Z" {
				if len(line) > 0 {
					line = append(line, line[0])
				}
				flush()
				continue
			}
		}
		need := map[string]int{"M": 1, "L": 1, "C": 3}[cmd]
		if need == 0 || i+2*need > len(toks) || (cmd != "M" && len(line) == 0) {
			return fmt.Errorf("path near %q", toks[min(i, len(toks)-1)])
		}
		p := make([][2]float64, need)
		for j := range 2 * need {
			v, err := strconv.ParseFloat(toks[i+j], 64)
			if err != nil {
				return err
			}
			p[j/2][j%2] = v
		}
		i += 2 * need
		switch cmd {
		case "M":
			flush()
			line = p
			cmd = "L" // лишние пары после M — это L
		case "L":
			line = append(line, p[0])
		case "C":
			ic.Straight = false
			line = append(line, bezier(line[len(line)-1], p[0], p[1], p[2])...)
		}
	}
	flush()
	return nil
}

// bezier — кубическая кривая отрезками, без начальной точки.
func bezier(a, b, c, d [2]float64) [][2]float64 {
	const n = 12
	out := make([][2]float64, n)
	for i := range out {
		t := float64(i+1) / n
		for k := range 2 {
			out[i][k] = math.Pow(1-t, 3)*a[k] + 3*(1-t)*(1-t)*t*b[k] + 3*(1-t)*t*t*c[k] + t*t*t*d[k]
		}
	}
	return out
}
