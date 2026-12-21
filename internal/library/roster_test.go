package library

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"agentbus/internal/clients"
	"agentbus/internal/paths"
)

// write crea un archivo de la biblioteca (ruta relativa).
func write(t *testing.T, rel, text string) {
	t.Helper()
	p := filepath.Join(paths.Library(), filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func team(t *testing.T) (string, []clients.Client) {
	t.Helper()
	h, cls := setup(t)
	_ = os.Remove(filepath.Join(paths.Library(), "agents", "rev.md"))
	_ = os.RemoveAll(filepath.Join(paths.Library(), "skills", "s1"))
	write(t, "agents/anna.md", "---\nname: anna\ncategory: planificacion\nnext: [jiwoon, danny]\n---\nx")
	write(t, "agents/adiris.md", "---\nname: adiris\ncategory: [diseño, desarrollo]\nneeds: [diseno-interfaces]\nnext: [jiwoon]\n---\nx")
	write(t, "agents/jiwoon.md", "---\nname: jiwoon\ncategory: desarrollo\nnext: adriana\n---\nx")
	write(t, "agents/danny.md", "---\nname: danny\ncategory:\n  - desarrollo\nnext:\n  - adriana\n---\nx")
	write(t, "agents/adriana.md", "---\nname: adriana\ncategory: calidad\nnext: tarhos\n---\nx")
	write(t, "agents/tarhos.md", "---\nname: tarhos\ncategory: devops\n---\nx")
	write(t, "skills/diseno-interfaces/SKILL.md", "---\nname: diseno-interfaces\ncategory: diseño\n---\nx")
	write(t, "rules/equipo.md", "---\ncategory: [desarrollo]\n---\nRegla del equipo.")
	return h, cls
}

func apply(t *testing.T, s *Selection, add bool, refs ...string) {
	t.Helper()
	c := LoadCatalog()
	for _, r := range refs {
		tg, err := c.Resolve(r)
		if err != nil {
			t.Fatal(err)
		}
		if add {
			s.Add(c, tg)
		} else {
			s.Remove(c, tg)
		}
	}
}

func active(s Selection) string { return Names(s.ActiveItems(LoadCatalog())) }

func TestCatalogDepsAreBidirectional(t *testing.T) {
	team(t)
	c := LoadCatalog()
	d := c.Deps(c.Find("jiwoon")[0])
	if Names(d.From) != "adiris, anna" || Names(d.Next) != "adriana" {
		t.Fatalf("jiwoon: recibe de %q, entrega a %q", Names(d.From), Names(d.Next))
	}
	if d := c.Deps(c.Find("diseno-interfaces")[0]); Names(d.NeededBy) != "adiris" {
		t.Fatalf("la skill la necesita adiris: %q", Names(d.NeededBy))
	}
	if d := c.Deps(c.Find("danny")[0]); Names(d.Next) != "adriana" {
		t.Fatalf("no se leyó la lista YAML en varias líneas: %q", Names(d.Next))
	}
	write(t, "agents/x.md", "---\nname: x\nneeds: [no-existe]\n---\nx")
	c = LoadCatalog()
	if d := c.Deps(c.Find("x")[0]); !slices.Equal(d.Missing, []string{"no-existe"}) {
		t.Fatalf("referencias rotas: %v", d.Missing)
	}
}

func TestDefaultSelectionIsEverything(t *testing.T) {
	h, cls := team(t)
	s, err := LoadSelection()
	if err != nil || !s.Everything() {
		t.Fatalf("%+v %v", s, err)
	}
	Sync(cls)
	for _, n := range []string{"anna", "adiris", "tarhos"} {
		if !paths.Exists(filepath.Join(h, ".a/agents", n+".md")) || !paths.Exists(filepath.Join(h, ".b/agents", n, "agent.json")) {
			t.Errorf("sin selección debería enlazarse todo: falta %s", n)
		}
	}
	if err := s.Save(); err != nil || paths.ConfigGet("roster") != nil {
		t.Fatal("el valor por defecto no debe dejar nada en config.json")
	}
}

func TestSelectionByCategoryPlusExceptions(t *testing.T) {
	team(t)
	var s Selection
	apply(t, &s, true, "desarrollo", "anna")
	if got := active(s); got != "adiris, anna, danny, jiwoon, agentbus, equipo" {
		t.Fatalf("activos: %s", got)
	}
	apply(t, &s, false, "danny")
	if err := s.Save(); err != nil {
		t.Fatal(err)
	}
	back, err := LoadSelection()
	if err != nil || active(back) != "adiris, anna, jiwoon, agentbus, equipo" {
		t.Fatalf("tras guardar y leer: %s (%v)", active(back), err)
	}
	// Lo que se añada a la categoría entra solo; lo quitado sigue quitado.
	write(t, "agents/nueva.md", "---\nname: nueva\ncategory: desarrollo\n---\nx")
	if got := active(back); got != "adiris, anna, jiwoon, nueva, agentbus, equipo" {
		t.Fatalf("activos: %s", got)
	}
	// Sin tildes ni mayúsculas, y volver a añadir la categoría deshace la excepción.
	apply(t, &back, true, "DISENO", "desarrollo")
	if got := active(back); !strings.Contains(got, "danny") || !strings.Contains(got, "diseno-interfaces") {
		t.Fatalf("activos: %s", got)
	}
	apply(t, &back, false, "diseno")
	if got := active(back); strings.Contains(got, "adiris") || strings.Contains(got, "diseno-interfaces") {
		t.Fatalf("no debería quedar nada de diseño: %s", got)
	}
}

func TestRemoveFromEverything(t *testing.T) {
	team(t)
	s := Selection{All: true}
	apply(t, &s, false, "tarhos")
	if strings.Contains(active(s), "tarhos") || !strings.Contains(active(s), "anna") {
		t.Fatalf("activos: %s", active(s))
	}
	apply(t, &s, true, "tarhos")
	if !s.Everything() {
		t.Fatalf("debería volver al valor por defecto: %+v", s)
	}
	apply(t, &s, false, "agentbus")
	if !s.Everything() {
		t.Fatal("la skill de agentbus no se puede desactivar")
	}
}

func TestRemoveCategoryKeepsSharedRules(t *testing.T) {
	team(t)
	write(t, "rules/equipo.md", "---\ncategory: [desarrollo, devops]\n---\nRegla del equipo.")
	s := Selection{All: true}
	apply(t, &s, false, "devops")
	if got := active(s); strings.Contains(got, "tarhos") || !strings.Contains(got, "equipo") {
		t.Fatalf("activos: %s", got)
	}
	s = Selection{}
	apply(t, &s, true, "devops")
	apply(t, &s, false, "devops")
	if got := active(s); got != "agentbus" {
		t.Fatalf("sin ninguna categoría suya, la regla tampoco queda: %s", got)
	}
}

func TestSyncFollowsSelection(t *testing.T) {
	h, cls := team(t)
	cls[0].Rules = []clients.RuleTarget{{Path: "~/.a/RULES.md", Format: "markdown"}}
	Sync(cls)
	mine := filepath.Join(h, ".a/agents/propio.md")
	_ = os.WriteFile(mine, []byte("mío"), 0o644)

	var s Selection
	apply(t, &s, true, "adiris")
	if err := s.Save(); err != nil {
		t.Fatal(err)
	}
	r := Sync(cls)
	if len(r.Errors)+len(r.Conflicts) > 0 {
		t.Fatalf("%v %v", r.Errors, r.Conflicts)
	}
	for p, want := range map[string]bool{
		".a/agents/adiris.md": true, ".b/agents/adiris/agent.json": true, ".a/skills/agentbus": true,
		".a/agents/jiwoon.md": false, ".b/agents/jiwoon": false, ".a/skills/diseno-interfaces": false,
		".a/RULES.md": false, ".a/agents/propio.md": true,
	} {
		if paths.Exists(filepath.Join(h, p)) != want {
			t.Errorf("%s: existe=%v, esperado %v", p, !want, want)
		}
	}
	if !paths.Exists(filepath.Join(paths.Library(), "agents/jiwoon.md")) {
		t.Fatal("nunca se debe borrar contenido de la biblioteca")
	}
	if err := (Selection{All: true}).Save(); err != nil {
		t.Fatal(err)
	}
	Sync(cls)
	if !paths.Exists(filepath.Join(h, ".a/agents/jiwoon.md")) || !paths.Exists(filepath.Join(h, ".a/RULES.md")) {
		t.Fatal("al volver a todo debería enlazarse de nuevo")
	}
}

func TestGapsAndCompleteFlow(t *testing.T) {
	team(t)
	var s Selection
	apply(t, &s, true, "adiris")
	c := LoadCatalog()
	adiris := c.Find("adiris")
	g := s.Gaps(c, adiris)
	if len(g.Needs) != 1 || g.Needs[0].Missing.Name != "diseno-interfaces" || len(g.Next) != 1 || g.Next[0].Missing.Name != "jiwoon" {
		t.Fatalf("huecos: %+v", g)
	}
	added := s.CompleteFlow(c, adiris)
	if Names(added) != "jiwoon, diseno-interfaces" {
		t.Fatalf("añadido: %s", Names(added))
	}
	if !s.Gaps(c, adiris).Empty() {
		t.Fatal("el flujo de adiris debería estar completo")
	}
	if strings.Contains(active(s), "tarhos") || strings.Contains(active(s), "danny") {
		t.Fatalf("no debe arrastrar al equipo entero: %s", active(s))
	}
	if added := s.CompleteFlow(c, added); Names(added) != "anna, adriana" && Names(added) != "adriana, anna" {
		t.Fatalf("repetirlo debería seguir avanzando: %s", Names(added))
	}
}

func TestNestedItemsArePublishedFlat(t *testing.T) {
	h, cls := team(t)
	Sync(cls)
	lib := paths.Library()
	// Mover un agente y una skill a subcarpetas no cambia lo que ven los clientes.
	_ = os.MkdirAll(filepath.Join(lib, "agents", "diseno"), 0o755)
	_ = os.Rename(filepath.Join(lib, "agents", "adiris.md"), filepath.Join(lib, "agents", "diseno", "otro-archivo.md"))
	_ = os.MkdirAll(filepath.Join(lib, "skills", "ui"), 0o755)
	_ = os.Rename(filepath.Join(lib, "skills", "diseno-interfaces"), filepath.Join(lib, "skills", "ui", "diseno-interfaces"))
	write(t, "skills/ui/diseno-interfaces/ejemplos/otra/SKILL.md", "---\nname: ejemplo\n---\nx") // material, no una skill
	r := Sync(cls)
	if len(r.Errors)+len(r.Conflicts) > 0 {
		t.Fatalf("%v %v", r.Errors, r.Conflicts)
	}
	for _, p := range []string{".a/agents/adiris.md", ".b/agents/adiris/agent.json", ".a/skills/diseno-interfaces/SKILL.md"} {
		if _, err := os.Stat(filepath.Join(h, p)); err != nil {
			t.Errorf("falta %s: %v", p, err)
		}
	}
	if paths.Exists(filepath.Join(h, ".a/skills/ejemplo")) || paths.Exists(filepath.Join(h, ".a/skills/ui")) {
		t.Fatal("solo se publican las skills, con su nombre")
	}
	if r := Sync(cls); len(r.Created)+len(r.Removed) != 0 {
		t.Fatalf("la segunda sincronización no debería cambiar nada: %+v", r)
	}
	// Un nombre repetido no se publica dos veces, y se avisa.
	write(t, "agents/z/adiris.md", "---\nname: adiris\n---\nrepetido")
	if r := Sync(cls); len(r.Conflicts) != 1 || !strings.Contains(r.Conflicts[0], "repetido") {
		t.Fatalf("conflictos: %v", r.Conflicts)
	}
}

func TestResolveAmbiguousAndStale(t *testing.T) {
	team(t)
	write(t, "skills/anna/SKILL.md", "---\nname: anna\n---\nx")
	c := LoadCatalog()
	if _, err := c.Resolve("anna"); err == nil || !strings.Contains(err.Error(), "agent:anna") {
		t.Fatalf("debería pedir que se concrete: %v", err)
	}
	if tg, err := c.Resolve("agente:anna"); err != nil || tg.Item.Kind != KindAgent {
		t.Fatalf("%+v %v", tg, err)
	}
	if _, err := c.Resolve("nadie"); err == nil {
		t.Fatal("un nombre que no existe es un error")
	}
	s := Selection{Categories: []string{"desarrollo", "vieja"}, Include: []string{"agent:ido"}}
	if got := s.Stale(c); !slices.Equal(got, []string{"category:vieja", "agent:ido"}) {
		t.Fatalf("obsoletos: %v", got)
	}
}

func TestImportKeepsImportedItemsActive(t *testing.T) {
	h, cls := team(t)
	var s Selection
	apply(t, &s, true, "anna")
	if err := s.Save(); err != nil {
		t.Fatal(err)
	}
	own := filepath.Join(h, ".a/skills/propia")
	_ = os.MkdirAll(own, 0o755)
	_ = os.WriteFile(filepath.Join(own, "SKILL.md"), []byte("---\nname: propia\n---\n"), 0o644)
	if _, _, err := Import(cls[0], cls); err != nil {
		t.Fatal(err)
	}
	if !paths.Exists(filepath.Join(own, "SKILL.md")) {
		t.Fatal("el cliente perdió la skill que se importó")
	}
}

func TestBrokenConfigIsNotOverwritten(t *testing.T) {
	_, cls := team(t)
	_ = os.WriteFile(paths.ConfigPath(), []byte(`{"roster": "adiris"}`), 0o600)
	if r := Sync(cls); len(r.Errors) != 1 {
		t.Fatalf("debería avisar de que la selección no es válida: %v", r.Errors)
	}
	broken := `{"library": "~/x", `
	_ = os.WriteFile(paths.ConfigPath(), []byte(broken), 0o600)
	if err := (Selection{Include: []string{"agent:anna"}}).Save(); err == nil {
		t.Fatal("no se puede guardar sobre un config.json ilegible")
	}
	if data, _ := os.ReadFile(paths.ConfigPath()); string(data) != broken {
		t.Fatalf("se perdió lo que había: %s", data)
	}
}
