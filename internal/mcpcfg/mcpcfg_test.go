package mcpcfg

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"agentbus/internal/clients"
)

func TestJSON(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "mcp.json")
	os.WriteFile(path, []byte(`{"mcpServers":{"mine":{"command":"x"}},"other":1}`), 0o644)
	spec := &clients.MCPSpec{Format: "json", Path: path, URLKey: "serverUrl"}
	srv := Server{Command: "/bin/agentbus", Args: []string{"mcp-exec", "ado"}}

	changed, err := Put(spec, "ado", srv)
	if err != nil || !changed {
		t.Fatalf("put: %v %v", changed, err)
	}
	if changed, _ := Put(spec, "ado", srv); changed {
		t.Fatal("segunda escritura no debería cambiar nada")
	}
	got, found, _ := Get(spec, "ado")
	if !found || !got.Equal(srv) {
		t.Fatalf("get: %+v %v", got, found)
	}
	if _, err := Put(spec, "remote", Server{URL: "https://x/mcp", Headers: map[string]string{"X-A": "1"}}); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(path)
	var m map[string]any
	json.Unmarshal(data, &m)
	servers := m["mcpServers"].(map[string]any)
	if servers["remote"].(map[string]any)["serverUrl"] != "https://x/mcp" || servers["mine"] == nil || m["other"] == nil {
		t.Fatalf("contenido inesperado: %s", data)
	}
	if removed, _ := Delete(spec, "ado"); !removed {
		t.Fatal("delete")
	}
	if _, found, _ := Get(spec, "ado"); found {
		t.Fatal("sigue ahí")
	}
	if _, err := Put(spec, "mal nombre", srv); err == nil {
		t.Fatal("debería rechazar el nombre")
	}
}

func TestTyped(t *testing.T) {
	spec := &clients.MCPSpec{Typed: true}
	e := toEntry(spec, Server{Command: "a"})
	if e["type"] != "stdio" {
		t.Fatal(e)
	}
	// Claude guarda "env": {} vacío: debe contar como igual.
	if !FromEntry(map[string]any{"type": "stdio", "command": "a", "args": []any{}, "env": map[string]any{}}).Equal(Server{Command: "a"}) {
		t.Fatal("vacío y ausente deberían ser iguales")
	}
}

func TestCodexTOML(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	orig := "model = \"o3\"\n\n[mcp_servers.hand]\ncommand = \"npx\"\nargs = [\"-y\", \"pkg@1\"]\n[mcp_servers.hand.env]\nA = \"1\"\n"
	os.WriteFile(path, []byte(orig), 0o600)
	spec := &clients.MCPSpec{Format: "codex-toml", Path: path}

	hand, found, _ := Get(spec, "hand")
	if !found || !hand.Equal(Server{Command: "npx", Args: []string{"-y", "pkg@1"}, Env: map[string]string{"A": "1"}}) {
		t.Fatalf("lectura de tabla escrita a mano: %+v", hand)
	}
	if _, err := Put(spec, "hand", Server{Command: "otro"}); err == nil {
		t.Fatal("no debe pisar una tabla escrita a mano")
	}
	a := Server{Command: "/bin/agentbus", Args: []string{"mcp"}}
	b := Server{Command: "/bin/agentbus", Args: []string{"mcp-exec", "ado"}, Env: map[string]string{"K": "v w"}}
	for _, step := range []struct {
		name string
		srv  Server
	}{{"agentbus", a}, {"ado", b}} {
		if changed, err := Put(spec, step.name, step.srv); err != nil || !changed {
			t.Fatalf("put %s: %v %v", step.name, changed, err)
		}
	}
	before, _ := os.ReadFile(path)
	for _, step := range []struct {
		name string
		srv  Server
	}{{"agentbus", a}, {"ado", b}} {
		if changed, _ := Put(spec, step.name, step.srv); changed {
			t.Fatalf("%s: no debería cambiar", step.name)
		}
	}
	if after, _ := os.ReadFile(path); string(after) != string(before) {
		t.Fatalf("el orden de los bloques cambió:\n%s", after)
	}
	got, found, _ := Get(spec, "ado")
	if !found || !got.Equal(b) {
		t.Fatalf("ida y vuelta: %+v", got)
	}
	if len(mustList(t, spec)) != 3 {
		t.Fatalf("list: %v", mustList(t, spec))
	}
	Delete(spec, "ado")
	Delete(spec, "agentbus")
	if data, _ := os.ReadFile(path); string(data) != orig {
		t.Fatalf("no quedó como estaba:\n%q\n%q", data, orig)
	}
}

func mustList(t *testing.T, s *clients.MCPSpec) map[string]Server {
	m, err := List(s)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func TestCommandFormat(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("usa un script de shell")
	}
	dir := t.TempDir()
	state := filepath.Join(dir, "state.json")
	log := filepath.Join(dir, "log")
	script := "#!/bin/sh\necho \"$@\" >> " + log + "\ncat >> " + log + "\n"
	bin := filepath.Join(dir, "fakeclient")
	os.WriteFile(bin, []byte(script), 0o755)
	os.WriteFile(state, []byte(`{"mcpServers":{"old":{"type":"stdio","command":"a","args":[],"env":{}}},"projects":{"/p":{"mcpServers":{"ado":{"command":"npx","args":["-y","@azure-devops/mcp","org"]}}}}}`), 0o600)
	spec := &clients.MCPSpec{Format: "command", Path: state, Typed: true, ProjectsKey: "projects",
		Add:    []string{bin, "add-json", "--scope", "user", "{name}", "-"},
		Remove: []string{bin, "remove", "{name}"}}

	if changed, err := Put(spec, "old", Server{Command: "a"}); err != nil || changed {
		t.Fatalf("igual: no debería ejecutar nada: %v %v", changed, err)
	}
	if _, err := Put(spec, "old", Server{Command: "b"}); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(log)
	got := string(data)
	if !strings.Contains(got, "remove old") || !strings.Contains(got, "add-json --scope user old -") || !strings.Contains(got, `{"command":"b","type":"stdio"}`) {
		t.Fatalf("comandos inesperados:\n%s", got)
	}
	projects, _ := ListProjects(spec)
	if PackageOf(projects["/p"]["ado"]) != "npx @azure-devops/mcp" {
		t.Fatalf("proyectos: %+v", projects)
	}
}

func TestPackageOf(t *testing.T) {
	cases := map[string]Server{
		"npx @azure-devops/mcp": {Command: "npx", Args: []string{"-y", "@azure-devops/mcp@2.11.1", "org"}},
		"npx @playwright/mcp":   {Command: "/usr/bin/npx", Args: []string{"@playwright/mcp@latest"}},
		"https://x/mcp":         {URL: "https://x/mcp"},
	}
	for want, s := range cases {
		if got := PackageOf(s); got != want {
			t.Errorf("%+v: %q, se esperaba %q", s, got, want)
		}
	}
}
