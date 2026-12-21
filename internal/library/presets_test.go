package library

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agentbus/internal/paths"
)

const teamPresets = `[
  {"name": "desarrollo", "title": "Desarrollo", "description": "d", "categories": ["planificacion", "desarrollo", "calidad", "devops"], "exclude": ["agent:tarhos"]},
  {"name": "diseno", "title": "Diseño", "categories": ["diseno"]}
]`

func TestPresetIsLiveAndAdjustable(t *testing.T) {
	team(t)
	write(t, "presets.json", teamPresets)
	var s Selection
	apply(t, &s, true, "preset:Diseño")
	if got := active(s); got != "adiris, agentbus, diseno-interfaces" {
		t.Fatalf("diseño: %s", got)
	}
	apply(t, &s, true, "tarhos")
	apply(t, &s, false, "adiris")
	if err := s.Save(); err != nil {
		t.Fatal(err)
	}
	// El equipo cambia la preselección: llega sin volver a elegir.
	write(t, "presets.json", strings.Replace(teamPresets, `["diseno"]`, `["diseno"], "include": ["agent:anna"]`, 1))
	s, err := LoadSelection()
	if err != nil {
		t.Fatal(err)
	}
	if got := active(s); got != "anna, tarhos, agentbus, diseno-interfaces" {
		t.Errorf("tras el cambio: %s", got)
	}
	apply(t, &s, false, "preset:diseno")
	if got := active(s); got != "tarhos, agentbus" {
		t.Errorf("sin la preselección: %s", got)
	}
}

func TestPresetAndCategoryWithTheSameName(t *testing.T) {
	team(t)
	write(t, "presets.json", teamPresets)
	var cat, preset Selection
	apply(t, &cat, true, "desarrollo")
	apply(t, &preset, true, "preset:desarrollo")
	if got := active(cat); got != "adiris, danny, jiwoon, agentbus, equipo" {
		t.Errorf("la categoría no cambia de significado: %s", got)
	}
	if got := active(preset); got != "adiris, adriana, anna, danny, jiwoon, agentbus, equipo" {
		t.Errorf("preselección: %s", got)
	}
	if _, err := LoadCatalog().Resolve("preset:nada"); err == nil || !strings.Contains(err.Error(), "desarrollo, diseno") {
		t.Errorf("debería decir cuáles hay: %v", err)
	}
}

// Un presets.json roto o sin la preselección elegida no puede dejar a nadie sin
// sus agentes, y se tiene que avisar.
func TestMissingPresetKeepsEverythingLinked(t *testing.T) {
	h, cls := team(t)
	write(t, "presets.json", teamPresets)
	var s Selection
	apply(t, &s, true, "preset:diseno")
	apply(t, &s, false, "adiris")
	if err := s.Save(); err != nil {
		t.Fatal(err)
	}
	danny := filepath.Join(h, ".a", "agents", "danny.md")
	if r := Sync(cls); len(r.Errors) > 0 || paths.Exists(danny) {
		t.Fatalf("errores=%v danny=%v", r.Errors, paths.Exists(danny))
	}
	for name, text := range map[string]string{"roto": "[{", "sin ella": "[]", "sin nombre": `[{"title": "x"}]`} {
		write(t, "presets.json", text)
		if r := Sync(cls); len(r.Errors) != 1 || !paths.Exists(danny) {
			t.Errorf("%s: errores=%v danny=%v", name, r.Errors, paths.Exists(danny))
		}
	}
	if err := os.Remove(filepath.Join(paths.Library(), "presets.json")); err != nil {
		t.Fatal(err)
	}
	s, err := LoadSelection()
	if err == nil || active(s) != "adriana, anna, danny, jiwoon, tarhos, agentbus, diseno-interfaces, equipo" {
		t.Errorf("err=%v activos=%s", err, active(s))
	}
	if got := s.Stale(LoadCatalog()); len(got) != 1 || got[0] != "preset:diseno" {
		t.Errorf("stale: %v", got)
	}
	write(t, "presets.json", teamPresets) // vuelve a estar: se recupera la elección
	if s, err = LoadSelection(); err != nil || active(s) != "agentbus, diseno-interfaces" {
		t.Errorf("err=%v activos=%s", err, active(s))
	}
}
