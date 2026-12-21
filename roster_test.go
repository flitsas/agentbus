package main

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"agentbus/internal/library"
)

func testCatalog(t *testing.T) library.Catalog {
	t.Helper()
	h := t.TempDir()
	t.Setenv("HOME", h)
	t.Setenv("USERPROFILE", h)
	t.Setenv("AGENTBUS_HOME", filepath.Join(h, ".agentbus"))
	lib := filepath.Join(h, "lib")
	t.Setenv("AGENTBUS_LIBRARY", lib)
	for rel, text := range map[string]string{
		"presets.json":                      `[{"name": "diseno", "title": "Diseño", "categories": ["diseno"]}]`,
		"agents/adiris.md":                  "---\nname: adiris\ncategory: diseno\nneeds: diseno-interfaces\nnext: jiwoon\n---\nx",
		"agents/jiwoon.md":                  "---\nname: jiwoon\ncategory: desarrollo\n---\nx",
		"skills/diseno-interfaces/SKILL.md": "---\nname: diseno-interfaces\ncategory: diseno\n---\nx",
	} {
		p := filepath.Join(lib, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return library.LoadCatalog()
}

// runMenu pulsa unas teclas y devuelve el resultado y la última pantalla.
func runMenu(cat library.Catalog, sel library.Selection, w, h int, keys string) (library.Selection, bool, string) {
	var out strings.Builder
	m := &menu{cat: cat, keys: newKeyReader(strings.NewReader(keys)), out: &out, size: func() (int, int) { return w, h }}
	sel, ok := m.run(sel)
	frames := strings.Split(out.String(), "\x1b[H")
	return sel, ok, frames[len(frames)-1]
}

const (
	up   = "\x1b[A"
	down = "\x1b[B"
)

func TestMenu(t *testing.T) {
	cat := testCatalog(t)
	all := library.Selection{All: true}
	for _, c := range []struct {
		name, keys string
		from       library.Selection
		ok         bool
		want       string
	}{
		{"todo", "\r\r", library.Selection{}, true, ""},
		{"preselección", down + "\r\r", all, true, "adiris, diseno-interfaces"},
		{"espacio también elige", down + " \r", all, true, "adiris, diseno-interfaces"},
		{"desmarcar", "\r \r", all, true, "jiwoon, diseno-interfaces"},
		{"flechas de aplicación", "\x1bOB\r\r", all, true, "adiris, diseno-interfaces"},
		{"desde cero, dando la vuelta", up + "\r" + down + " \r", all, true, "jiwoon"},
		{"completar el flujo", up + "\rf\r", all, true, "adiris, jiwoon, diseno-interfaces"},
		{"desmarcar todo", "\ra" + up + " \r", all, true, "diseno-interfaces"},
		{"esc vuelve sin perder lo marcado", up + "\r \x1b\r\r", all, true, "adiris"},
		{"salir en el primer paso", "q", all, false, ""},
		{"salir en el detalle", "\r q", all, false, ""},
		{"Ctrl+C", "\r \x03", all, false, ""},
		{"entrada cerrada", "\r ", all, false, ""},
	} {
		sel, ok, frame := runMenu(cat, c.from, 100, 30, c.keys)
		want := c.want
		if want == "" {
			want = library.Names(c.from.ActiveItems(cat))
		}
		if c.name == "todo" { // «Mi selección» va primero si no es ninguna conocida
			want = ""
		}
		if got := library.Names(sel.ActiveItems(cat)); ok != c.ok || got != want {
			t.Errorf("%s: ok=%v activos=%q, se esperaba %v %q\n%s", c.name, ok, got, c.ok, want, frame)
		}
	}
}

func TestMenuStartsOnCurrentChoice(t *testing.T) {
	cat := testCatalog(t)
	var preset library.Selection
	preset.AddPreset(cat, cat.Presets[0])
	if sel, ok, _ := runMenu(cat, preset, 100, 30, "\r\r"); !ok || !sel.IsPreset(cat.Presets[0]) {
		t.Errorf("con una preselección, el cursor empieza en ella: %+v", sel)
	}
	preset.RemoveItem(cat.Find("adiris")[0])
	sel, ok, _ := runMenu(cat, preset, 100, 30, "\r\r")
	if !ok || library.Names(sel.ActiveItems(cat)) != "diseno-interfaces" {
		t.Errorf("una preselección con cambios se conserva como «Mi selección»: %+v", sel)
	}
}

func TestMenuFitsTheTerminal(t *testing.T) {
	cat := testCatalog(t)
	for i := range 40 {
		cat.Items = append(cat.Items, library.Item{Kind: library.KindSkill, Name: fmt.Sprintf("skill-%02d", i), Description: strings.Repeat("palabra ñandú ", 40), Categories: []string{"diseno"}})
	}
	ansi := regexp.MustCompile("\x1b\\[[0-9;?]*[a-zA-Z]")
	for _, size := range [][2]int{{120, 40}, {80, 24}, {40, 12}, {20, 5}} {
		for _, keys := range []string{"", "\r", "\r" + strings.Repeat(down, 25), "\r" + up, "\r\x1b[6~\x1b[6~\x1b[5~"} {
			_, _, frame := runMenu(cat, library.Selection{All: true}, size[0], size[1], keys)
			rows := strings.Split(ansi.ReplaceAllString(frame, ""), "\r\n")
			if len(rows) > size[1] {
				t.Errorf("%v %q: %d filas", size, keys, len(rows))
			}
			cursor := false
			for _, r := range rows {
				cursor = cursor || strings.HasPrefix(r, "> ")
				if len([]rune(r)) >= size[0] {
					t.Errorf("%v %q: fila demasiado ancha: %q", size, keys, r)
				}
			}
			if !cursor && size[1] > 10 {
				t.Errorf("%v %q: no se ve el cursor:\n%s", size, keys, strings.Join(rows, "\n"))
			}
		}
	}
}

func TestMenuShowsDependencies(t *testing.T) {
	cat := testCatalog(t)
	_, _, frame := runMenu(cat, library.Selection{All: true}, 100, 30, up+"\r ")
	for _, want := range []string{"diseno-interfaces (sin activar)", "jiwoon (sin activar)", "! Falta algo imprescindible: adiris necesita diseno-interfaces"} {
		if !strings.Contains(frame, want) {
			t.Errorf("falta %q en:\n%s", want, frame)
		}
	}
}

func TestPrintGaps(t *testing.T) {
	cat := testCatalog(t)
	var out strings.Builder
	printGaps(&out, cat, library.Selection{Include: []string{"agent:adiris"}})
	for _, want := range []string{"adiris necesita diseno-interfaces", "agentbus library add skill:diseno-interfaces", "adiris entrega a jiwoon"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("falta %q en:\n%s", want, out.String())
		}
	}
	out.Reset()
	printGaps(&out, cat, library.Selection{Include: []string{"agent:jiwoon"}})
	if !strings.Contains(out.String(), "jiwoon recibe de adiris") {
		t.Errorf("al elegir jiwoon se debería ver quién le entrega:\n%s", out.String())
	}
	out.Reset()
	var preset library.Selection
	preset.AddPreset(cat, cat.Presets[0])
	printGaps(&out, cat, preset)
	if out.Len() != 0 {
		t.Errorf("lo que una preselección deja fuera es a propósito:\n%s", out.String())
	}
}
