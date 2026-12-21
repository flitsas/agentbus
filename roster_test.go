package main

import (
	"os"
	"path/filepath"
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

func TestSelectMenu(t *testing.T) {
	cat := testCatalog(t)
	var out strings.Builder
	sel, ok := selectMenu(strings.NewReader("nada\nadiris\nf\nxyz\n99\ng\n"), &out, cat, library.Selection{All: true})
	if !ok || library.Names(sel.ActiveItems(cat)) != "adiris, jiwoon, diseno-interfaces" {
		t.Fatalf("ok=%v activos=%s\n%s", ok, library.Names(sel.ActiveItems(cat)), out.String())
	}
	for _, want := range []string{"diseno-interfaces (sin activar)", "jiwoon (sin activar)", "Añadido: jiwoon, diseno-interfaces", "xyz", "No hay ningún elemento 99"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("falta %q en:\n%s", want, out.String())
		}
	}
	if _, ok := selectMenu(strings.NewReader("1\nq\n"), &out, cat, library.Selection{All: true}); ok {
		t.Fatal("salir con q no guarda")
	}
	if _, ok := selectMenu(strings.NewReader("1\n"), &out, cat, library.Selection{All: true}); ok {
		t.Fatal("cerrar la entrada no guarda")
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
}
