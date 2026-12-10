package library

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"agentbus/internal/clients"
	"agentbus/internal/paths"
)

func setup(t *testing.T) (string, []clients.Client) {
	t.Helper()
	h := t.TempDir()
	t.Setenv("HOME", h)
	t.Setenv("USERPROFILE", h)
	t.Setenv("AGENTBUS_HOME", filepath.Join(h, ".agentbus"))
	for _, d := range []string{".a", ".b"} {
		_ = os.MkdirAll(filepath.Join(h, d), 0o755)
	}
	cls := []clients.Client{
		{ID: "a", Detect: []string{"~/.a"}, Skills: []string{"~/.a/skills"}, Agents: []clients.AgentTarget{{Dir: "~/.a/agents", Format: "markdown"}}},
		{ID: "b", Detect: []string{"~/.b"}, Skills: []string{"~/.b/skills"}, Agents: []clients.AgentTarget{{Dir: "~/.b/agents", Format: "antigravity"}}},
	}
	if err := Ensure(); err != nil {
		t.Fatal(err)
	}
	lib := paths.Library()
	_ = os.MkdirAll(filepath.Join(lib, "skills", "s1"), 0o755)
	_ = os.WriteFile(filepath.Join(lib, "skills", "s1", "SKILL.md"), []byte("---\nname: s1\n---\nx"), 0o644)
	_ = os.WriteFile(filepath.Join(lib, "agents", "rev.md"), []byte("---\nname: rev\ndescription: revisa\ntools: Read, Grep\n---\nRevisa bien."), 0o644)
	return h, cls
}

func TestSyncLinksGeneratesAndCleans(t *testing.T) {
	h, cls := setup(t)
	r := Sync(cls)
	if len(r.Errors) > 0 || len(r.Conflicts) > 0 {
		t.Fatalf("errores=%v conflictos=%v", r.Errors, r.Conflicts)
	}
	for _, p := range []string{".a/skills/s1/SKILL.md", ".a/skills/agentbus/SKILL.md", ".a/agents/rev.md", ".b/skills/s1/SKILL.md", ".b/agents/rev/agent.json"} {
		if !paths.Exists(filepath.Join(h, p)) {
			t.Errorf("falta %s", p)
		}
	}
	data, _ := os.ReadFile(filepath.Join(h, ".b/agents/rev/agent.json"))
	if !strings.Contains(string(data), "view_file") || !strings.Contains(string(data), "grep_search") || strings.Contains(string(data), "run_command") {
		t.Fatalf("herramientas mal traducidas: %s", data)
	}
	if r2 := Sync(cls); len(r2.Created) != 0 {
		t.Fatalf("la segunda sincronización no debería crear nada: %+v", r2.Created)
	}
	// Quitar un elemento de la biblioteca lo quita de los clientes.
	_ = os.RemoveAll(filepath.Join(paths.Library(), "skills", "s1"))
	r3 := Sync(cls)
	if len(r3.Removed) != 2 || paths.Exists(filepath.Join(h, ".a/skills/s1")) {
		t.Fatalf("eliminados=%+v", r3.Removed)
	}
	if !paths.Exists(filepath.Join(paths.Library(), "agents", "rev.md")) {
		t.Fatal("nunca se debe borrar contenido de la biblioteca")
	}
}

func TestConflictIsNotOverwritten(t *testing.T) {
	h, cls := setup(t)
	mine := filepath.Join(h, ".a", "skills", "s1")
	_ = os.MkdirAll(mine, 0o755)
	_ = os.WriteFile(filepath.Join(mine, "SKILL.md"), []byte("mía"), 0o644)
	r := Sync(cls)
	if len(r.Conflicts) != 1 {
		t.Fatalf("conflictos = %v", r.Conflicts)
	}
	if data, _ := os.ReadFile(filepath.Join(mine, "SKILL.md")); string(data) != "mía" {
		t.Fatal("se sobrescribió un archivo del usuario")
	}
}

func TestImportAndUnlinkMaterialize(t *testing.T) {
	h, cls := setup(t)
	own := filepath.Join(h, ".a", "skills", "propia")
	_ = os.MkdirAll(own, 0o755)
	_ = os.WriteFile(filepath.Join(own, "SKILL.md"), []byte("---\nname: propia\n---\n"), 0o644)
	imported, _, err := Import(cls[0], cls)
	if err != nil || len(imported) != 1 {
		t.Fatalf("importado=%v err=%v", imported, err)
	}
	if !paths.Exists(filepath.Join(paths.Library(), "skills", "propia", "SKILL.md")) || !paths.Exists(filepath.Join(h, ".b", "skills", "propia")) {
		t.Fatal("la skill importada debería estar en la biblioteca y en el otro cliente")
	}
	Unlink(true)
	st, err := os.Lstat(filepath.Join(h, ".a", "skills", "propia"))
	if err != nil || st.Mode()&os.ModeSymlink != 0 {
		t.Fatalf("tras desinstalar debería ser una copia real: %v", err)
	}
	if paths.Exists(filepath.Join(h, ".a", "skills", "agentbus")) {
		t.Fatal("la skill de agentbus debería eliminarse")
	}
}

func TestAntigravityRoundTrip(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "x.md")
	_ = os.WriteFile(src, []byte("---\nname: x\ndescription: d\n---\nCuerpo"), 0o644)
	if err := writeAntigravity(src, filepath.Join(dir, "x")); err != nil {
		t.Fatal(err)
	}
	md, err := antigravityToMarkdown(filepath.Join(dir, "x", "agent.json"))
	if err != nil {
		t.Fatal(err)
	}
	a := ParseAgent(md)
	if a.Meta["name"] != "x" || a.Meta["description"] != "d" || a.Body != "Cuerpo" {
		t.Fatalf("ida y vuelta: %+v", a)
	}
}

func TestReinstallAdoptsIdenticalCopies(t *testing.T) {
	h, cls := setup(t)
	Sync(cls)
	Unlink(true) // deja copias reales
	r := Sync(cls)
	if len(r.Conflicts) != 0 {
		t.Fatalf("las copias idénticas no deberían ser conflicto: %v", r.Conflicts)
	}
	st, _ := os.Lstat(filepath.Join(h, ".a", "skills", "s1"))
	if runtime.GOOS != "windows" && st.Mode()&os.ModeSymlink == 0 {
		t.Fatal("debería volver a ser un enlace")
	}
}

func TestRelocateMovesAndRelinks(t *testing.T) {
	h, cls := setup(t)
	Sync(cls)
	old := paths.Library()
	moved, from, r, err := Relocate("~/ai-library", runtime.GOOS, cls)
	if err != nil || !moved || from != old {
		t.Fatalf("moved=%v from=%s err=%v", moved, from, err)
	}
	want := filepath.Join(h, "ai-library")
	if paths.Library() != want {
		t.Fatalf("Library() = %s, esperado %s", paths.Library(), want)
	}
	if paths.Exists(old) || !paths.Exists(filepath.Join(want, "agents", "rev.md")) {
		t.Fatal("el contenido debería haberse movido")
	}
	if len(r.Conflicts) > 0 || len(r.Errors) > 0 {
		t.Fatalf("conflictos=%v errores=%v", r.Conflicts, r.Errors)
	}
	if runtime.GOOS != "windows" {
		dest, err := os.Readlink(filepath.Join(h, ".a", "skills", "s1"))
		if err != nil || dest != filepath.Join(want, "skills", "s1") {
			t.Fatalf("el enlace debería apuntar a la nueva ubicación: %s (%v)", dest, err)
		}
	}
	if setting := paths.LibrarySetting(runtime.GOOS); setting != "~/ai-library" {
		t.Fatalf("se debería guardar la ruta tal como se escribió: %q", setting)
	}
}

func TestLibrarySettingPerOS(t *testing.T) {
	h, _ := setup(t)
	_ = paths.SetLibrarySetting("default", "~/comun")
	other := "windows"
	if runtime.GOOS == "windows" {
		other = "linux"
	}
	_ = paths.SetLibrarySetting(other, "~/solo-otro-so")
	if got := paths.Library(); got != filepath.Join(h, "comun") {
		t.Fatalf("debería usar 'default' en este sistema: %s", got)
	}
	_ = paths.SetLibrarySetting(runtime.GOOS, "~/propia")
	if got := paths.Library(); got != filepath.Join(h, "propia") {
		t.Fatalf("debería usar la entrada de este sistema: %s", got)
	}
	t.Setenv("AGENTBUS_LIBRARY", filepath.Join(h, "env"))
	if got := paths.Library(); got != filepath.Join(h, "env") {
		t.Fatalf("AGENTBUS_LIBRARY debería tener prioridad: %s", got)
	}
}

func TestRulesBlockAndCommands(t *testing.T) {
	h, cls := setup(t)
	cls[0].Rules = []clients.RuleTarget{{Path: "~/.a/RULES.md", Format: "markdown"}}
	cls[0].Slash = []string{"~/.a/commands"}
	cls[1].Rules = []clients.RuleTarget{{Path: "~/.a/RULES.md", Format: "markdown"}} // compartido: no se duplica
	rulesFile := filepath.Join(h, ".a", "RULES.md")
	_ = os.WriteFile(rulesFile, []byte("# Mis reglas personales\nNo usar tabs.\n"), 0o644)
	lib := paths.Library()
	_ = os.WriteFile(filepath.Join(lib, "rules", "10-estilo.md"), []byte("---\ntitle: estilo\n---\nUsa español en los commits."), 0o644)
	_ = os.WriteFile(filepath.Join(lib, "commands", "revisar.md"), []byte("Revisa el diff actual."), 0o644)

	Sync(cls)
	data, _ := os.ReadFile(rulesFile)
	s := string(data)
	if !strings.HasPrefix(s, "# Mis reglas personales\nNo usar tabs.\n") || strings.Count(s, "Usa español en los commits.") != 1 || strings.Contains(s, "title: estilo") {
		t.Fatalf("bloque de reglas incorrecto:\n%s", s)
	}
	if !paths.Exists(filepath.Join(h, ".a", "commands", "revisar.md")) {
		t.Fatal("falta el comando enlazado")
	}
	Sync(cls) // idempotente
	if data2, _ := os.ReadFile(rulesFile); string(data2) != s {
		t.Fatalf("la segunda sincronización cambió el archivo:\n%s", data2)
	}
	// Quitar la regla de la biblioteca quita el bloque y deja el contenido propio.
	_ = os.Remove(filepath.Join(lib, "rules", "10-estilo.md"))
	Sync(cls)
	if data3, _ := os.ReadFile(rulesFile); string(data3) != "# Mis reglas personales\nNo usar tabs.\n" {
		t.Fatalf("debería quedar solo el contenido propio:\n%q", data3)
	}
}
