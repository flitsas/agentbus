package clients

import (
	"os"
	"path/filepath"
	"testing"

	"agentbus/internal/paths"
)

func TestBuiltinsValid(t *testing.T) {
	t.Setenv("AGENTBUS_HOME", t.TempDir())
	all, errs := Load()
	if len(errs) > 0 {
		t.Fatal(errs)
	}
	ids := map[string]bool{}
	for _, c := range all {
		ids[c.ID] = true
	}
	for _, id := range []string{"claude", "codex", "cursor", "agy", "antigravity"} {
		if !ids[id] {
			t.Errorf("falta el cliente incluido %s", id)
		}
	}
}

func TestUserDefinitionOverrides(t *testing.T) {
	home := t.TempDir()
	t.Setenv("AGENTBUS_HOME", home)
	dir := filepath.Join(home, "clients")
	_ = os.MkdirAll(dir, 0o755)
	_ = os.WriteFile(filepath.Join(dir, "nuevo.json"), []byte(`{"id":"nuevo","commands":["nuevo-cli"],"wrap":true}`), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "claude.json"), []byte(`{"id":"claude","name":"Claude personalizado"}`), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "malo.json"), []byte(`{"id":"malo","mcp":{"format":"xml"}}`), 0o644)
	all, errs := Load()
	if len(errs) != 1 {
		t.Fatalf("se esperaba 1 error (malo.json), got %v", errs)
	}
	c, ok := Get("nuevo-cli")
	if !ok || c.ID != "nuevo" || c.Delivery != "notify" {
		t.Fatalf("cliente nuevo = %+v", c)
	}
	for _, c := range all {
		if c.ID == "claude" && c.Name != "Claude personalizado" {
			t.Fatal("la definición personal debería reemplazar a la incluida")
		}
	}
}

func TestInteractive(t *testing.T) {
	c, _ := Get("claude")
	cases := map[string]bool{"": true, "arregla el bug": true, "-p hola": false, "--print=x": false, "mcp list": false, "--model opus": true}
	for args, want := range cases {
		var a []string
		if args != "" {
			a = splitArgs(args)
		}
		if got := c.Interactive(a); got != want {
			t.Errorf("Interactive(%q) = %v, esperado %v", args, got, want)
		}
	}
}

func splitArgs(s string) []string {
	var out []string
	cur := ""
	for _, r := range s + " " {
		if r == ' ' {
			if cur != "" {
				out = append(out, cur)
			}
			cur = ""
			continue
		}
		cur += string(r)
	}
	return out
}

func TestExpand(t *testing.T) {
	t.Setenv("CODEX_HOME", "")
	home, _ := os.UserHomeDir()
	if got := paths.Expand("{env:CODEX_HOME|~/.codex}/config.toml"); got != filepath.Join(home, ".codex", "config.toml") {
		t.Fatalf("got %s", got)
	}
	t.Setenv("CODEX_HOME", filepath.Join(home, "otro"))
	if got := paths.Expand("{env:CODEX_HOME|~/.codex}/config.toml"); got != filepath.Join(home, "otro", "config.toml") {
		t.Fatalf("got %s", got)
	}
}

func TestProjectSpecValidation(t *testing.T) {
	ok := `{"id":"x","project":{"skills":[".x/skills"],"rules":[{"dir":".x/rules","format":"cursor"}]}}`
	if _, err := parse([]byte(ok), "prueba"); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{
		`{"skills":["/abs"]}`, `{"skills":["~/.x"]}`, `{"skills":["../fuera"]}`,
		`{"rules":[{"dir":".x","format":"otro"}]}`, `{"agents":[{"dir":".x","format":"otro"}]}`,
	} {
		if _, err := parse([]byte(`{"id":"x","project":`+bad+`}`), "prueba"); err == nil {
			t.Errorf("debería rechazar %s", bad)
		}
	}
}
