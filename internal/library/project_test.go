package library

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agentbus/internal/clients"
	"agentbus/internal/paths"
)

func projectSetup(t *testing.T) (root string, cls []clients.Client) {
	t.Helper()
	h := t.TempDir()
	t.Setenv("HOME", h)
	t.Setenv("USERPROFILE", h)
	t.Setenv("AGENTBUS_HOME", filepath.Join(h, ".agentbus"))
	t.Setenv("AGENTBUS_LIBRARY", "")
	for _, d := range []string{".a", ".b"} {
		_ = os.MkdirAll(filepath.Join(h, d), 0o755)
	}
	cls = []clients.Client{
		{ID: "a", Detect: []string{"~/.a"}, Project: &clients.ProjectSpec{
			Skills: []string{".a/skills"},
			Agents: []clients.AgentTarget{{Dir: ".a/agents", Format: "markdown"}},
			Slash:  []string{".a/commands"},
			Rules:  []clients.RuleDir{{Dir: ".a/rules", Format: "markdown"}},
		}},
		{ID: "b", Detect: []string{"~/.b"}, Project: &clients.ProjectSpec{
			Agents: []clients.AgentTarget{{Dir: ".b/agents", Format: "antigravity"}},
			Rules:  []clients.RuleDir{{Dir: ".b/rules", Format: "cursor"}},
		}},
	}
	root = filepath.Join(h, "src", "proyecto")
	src := filepath.Join(root, ProjectDir)
	write := func(rel, text string) {
		p := filepath.Join(src, rel)
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("skills/facturar/SKILL.md", "---\nname: facturar\n---\nx")
	write("agents/erp.md", "---\nname: erp\ndescription: integra el ERP\ntools: Read, Grep\n---\nConoce el ERP.")
	write("commands/desplegar.md", "Despliega a staging.")
	write("rules/precios.md", "Los precios se calculan siempre en PricingService.")
	_ = os.MkdirAll(filepath.Join(root, ".git", "info"), 0o755)
	_ = os.WriteFile(filepath.Join(root, ".git", "info", "exclude"), []byte("# mío\n*.log\n"), 0o644)
	return root, cls
}

func TestFindProject(t *testing.T) {
	root, _ := projectSetup(t)
	deep := filepath.Join(root, "a", "b")
	_ = os.MkdirAll(deep, 0o755)
	if got := FindProject(deep); got != root {
		t.Fatalf("FindProject = %q, quiero %q", got, root)
	}
	// La carpeta personal nunca es un proyecto (ahí está la biblioteca).
	home, _ := os.UserHomeDir()
	_ = os.MkdirAll(filepath.Join(home, ProjectDir), 0o755)
	if got := FindProject(filepath.Join(home, "src")); got != "" {
		t.Fatalf("no debe subir hasta la carpeta personal: %q", got)
	}
}

func TestSyncProject(t *testing.T) {
	root, cls := projectSetup(t)
	r := SyncProject(root, cls)
	if len(r.Errors) > 0 || len(r.Conflicts) > 0 {
		t.Fatalf("errores=%v conflictos=%v", r.Errors, r.Conflicts)
	}
	for _, p := range []string{".a/skills/facturar/SKILL.md", ".a/agents/erp.md", ".a/commands/desplegar.md", ".a/rules/precios.md", ".b/agents/erp/agent.json", ".b/rules/precios.mdc"} {
		if !paths.Exists(filepath.Join(root, p)) {
			t.Errorf("falta %s", p)
		}
	}
	if dest, err := os.Readlink(filepath.Join(root, ".a", "agents", "erp.md")); err == nil && filepath.IsAbs(dest) {
		t.Errorf("el enlace debería ser relativo: %s", dest)
	}
	mdc, _ := os.ReadFile(filepath.Join(root, ".b", "rules", "precios.mdc"))
	if !strings.HasPrefix(string(mdc), "---\nalwaysApply: true\n---") {
		t.Errorf("regla de Cursor sin frontmatter: %q", mdc)
	}
	ex, _ := os.ReadFile(filepath.Join(root, ".git", "info", "exclude"))
	if !strings.HasPrefix(string(ex), "# mío\n*.log\n") || !strings.Contains(string(ex), "/.a/agents/erp.md\n") || !strings.Contains(string(ex), "/.b/rules/precios.mdc\n") {
		t.Fatalf("exclude:\n%s", ex)
	}
	if r2 := SyncProject(root, cls); len(r2.Created) != 0 {
		t.Fatalf("la segunda sincronización no debería crear nada: %+v", r2.Created)
	}

	// Un archivo propio del proyecto con el mismo nombre no se pisa.
	_ = os.WriteFile(filepath.Join(root, ProjectDir, "commands", "propio.md"), []byte("x"), 0o644)
	_ = os.WriteFile(filepath.Join(root, ".a", "commands", "propio.md"), []byte("del proyecto"), 0o644)
	if r3 := SyncProject(root, cls); len(r3.Conflicts) != 1 {
		t.Fatalf("conflictos = %v", r3.Conflicts)
	}
	if data, _ := os.ReadFile(filepath.Join(root, ".a", "commands", "propio.md")); string(data) != "del proyecto" {
		t.Fatal("pisó un archivo del proyecto")
	}

	// Quitar algo de .flitai lo quita de los clientes y del exclude.
	_ = os.Remove(filepath.Join(root, ProjectDir, "rules", "precios.md"))
	r4 := SyncProject(root, cls)
	if len(r4.Removed) != 2 || paths.Exists(filepath.Join(root, ".a", "rules", "precios.md")) || paths.Exists(filepath.Join(root, ".b", "rules", "precios.mdc")) {
		t.Fatalf("eliminados = %+v", r4.Removed)
	}
	ex, _ = os.ReadFile(filepath.Join(root, ".git", "info", "exclude"))
	if strings.Contains(string(ex), "precios") {
		t.Fatalf("exclude sin limpiar:\n%s", ex)
	}

	// Desinstalar quita los enlaces y deja el exclude como estaba.
	UnlinkProjects()
	if paths.Exists(filepath.Join(root, ".a", "agents", "erp.md")) || !paths.Exists(filepath.Join(root, ProjectDir, "agents", "erp.md")) {
		t.Fatal("UnlinkProjects debe quitar el enlace y conservar el original")
	}
	if ex, _ = os.ReadFile(filepath.Join(root, ".git", "info", "exclude")); string(ex) != "# mío\n*.log\n" {
		t.Fatalf("exclude tras desinstalar:\n%q", ex)
	}
}

func TestProjectWorktreeExclude(t *testing.T) {
	root, cls := projectSetup(t)
	// Worktree: .git es un archivo que apunta a <común>/worktrees/<n>.
	common := filepath.Join(root, ".git")
	wt := filepath.Join(filepath.Dir(root), "wt")
	gd := filepath.Join(common, "worktrees", "wt")
	_ = os.MkdirAll(gd, 0o755)
	_ = os.WriteFile(filepath.Join(gd, "commondir"), []byte("../..\n"), 0o644)
	_ = os.MkdirAll(filepath.Join(wt, ProjectDir, "agents"), 0o755)
	_ = os.WriteFile(filepath.Join(wt, ".git"), []byte("gitdir: "+gd+"\n"), 0o644)
	_ = os.WriteFile(filepath.Join(wt, ProjectDir, "agents", "wt.md"), []byte("---\nname: wt\n---\nx"), 0o644)
	SyncProject(wt, cls)
	ex, _ := os.ReadFile(filepath.Join(common, "info", "exclude"))
	if !strings.Contains(string(ex), "/.a/agents/wt.md") {
		t.Fatalf("exclude del worktree:\n%s", ex)
	}
}

func TestRuleAndAgentFormats(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "r.md")
	_ = os.WriteFile(src, []byte("---\ndescription: precios\nglobs: src/billing/**, **/*.sql\n---\nUsa PricingService.\n"), 0o644)
	read := func(format string) string {
		out := filepath.Join(dir, format+".out")
		if err := writeRule(format, src, out); err != nil {
			t.Fatal(err)
		}
		data, _ := os.ReadFile(out)
		return string(data)
	}
	if got := read("claude"); !strings.Contains(got, "paths:\n  - \"src/billing/**\"\n  - \"**/*.sql\"\n---") || !strings.HasSuffix(got, "Usa PricingService.\n") {
		t.Errorf("claude:\n%s", got)
	}
	if got := read("cursor"); !strings.Contains(got, "description: precios\nglobs: src/billing/**,**/*.sql\nalwaysApply: false\n") {
		t.Errorf("cursor:\n%s", got)
	}
	if got := read("antigravity"); !strings.Contains(got, "trigger: glob\nglobs: **/src/billing/**, **/*.sql\n") {
		t.Errorf("antigravity:\n%s", got)
	}
	_ = os.WriteFile(src, []byte("Siempre en español.\n"), 0o644)
	if got := read("antigravity"); got != "---\ntrigger: always_on\n---\n\nSiempre en español.\n" {
		t.Errorf("antigravity sin globs:\n%q", got)
	}
	if got := read("claude"); got != "Siempre en español.\n" {
		t.Errorf("claude sin globs:\n%q", got)
	}

	agent := filepath.Join(dir, "erp.md")
	_ = os.WriteFile(agent, []byte("---\nname: erp\ndescription: Integra el ERP: pedidos y facturas\ntools: Read, Grep, Bash\nmodel: opus\n---\nConoce el ERP.\n"), 0o644)
	out := filepath.Join(dir, "erp.out.md")
	if err := writeAntigravityMD(agent, out); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(out)
	want := "---\nname: erp\ndescription: \"Integra el ERP: pedidos y facturas\"\nsubagent: true\nmainAgent: false\ntools: [read_file, run_command, manage_task]\n---\n\nConoce el ERP.\n"
	if string(data) != want {
		t.Errorf("agente Antigravity:\n%s", data)
	}
}
