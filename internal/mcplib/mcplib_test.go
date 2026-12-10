package mcplib

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agentbus/internal/clients"
	"agentbus/internal/mcpcfg"
	"agentbus/internal/secrets"
)

type env struct {
	lib    string
	cls    []clients.Client
	cursor *clients.MCPSpec
	codex  *clients.MCPSpec
}

func setup(t *testing.T) env {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("AGENTBUS_HOME", filepath.Join(home, ".agentbus"))
	lib := filepath.Join(home, ".flitAi")
	t.Setenv("AGENTBUS_LIBRARY", lib)
	t.Setenv("AGENTBUS_SECRETS", "file")
	os.MkdirAll(filepath.Join(lib, "mcp"), 0o755)
	os.MkdirAll(filepath.Join(home, ".cursor"), 0o755)
	os.MkdirAll(filepath.Join(home, ".codex"), 0o755)
	cursor := &clients.MCPSpec{Format: "json", Path: filepath.Join(home, ".cursor", "mcp.json")}
	codex := &clients.MCPSpec{Format: "codex-toml", Path: filepath.Join(home, ".codex", "config.toml")}
	return env{lib: lib, cursor: cursor, codex: codex, cls: []clients.Client{
		{ID: "cursor", Detect: []string{filepath.Join(home, ".cursor")}, MCP: cursor},
		{ID: "codex", Detect: []string{filepath.Join(home, ".codex")}, MCP: codex},
		{ID: "ausente", Detect: []string{filepath.Join(home, "nada")}, MCP: &clients.MCPSpec{Format: "json", Path: filepath.Join(home, "nada.json")}},
	}}
}

func (e env) def(t *testing.T, name, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(e.lib, "mcp", name+".json"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestSync(t *testing.T) {
	e := setup(t)
	e.def(t, "ado", `{"command":"npx","args":["-y","@azure-devops/mcp@2.11.1","${env:ADO_ORG|miorg}","-a","azcli"]}`)
	e.def(t, "docs", `{"url":"https://example.com/mcp","headers":{"X-MCP-Readonly":"true"},"clients":["cursor"]}`)
	e.def(t, "off", `{"command":"x","disabled":true}`)

	r := Sync(e.cls, "/bin/agentbus")
	if len(r.Errors) > 0 || len(r.Conflicts) > 0 || len(r.Added) != 3 {
		t.Fatalf("primera sincronización: %+v", r)
	}
	got, found, _ := mcpcfg.Get(e.cursor, "ado")
	if !found || !got.Equal(mcpcfg.Server{Command: "/bin/agentbus", Args: []string{"mcp-exec", "ado"}}) {
		t.Fatalf("cursor ado: %+v", got)
	}
	if _, found, _ := mcpcfg.Get(e.codex, "docs"); found {
		t.Fatal("docs solo es para cursor")
	}
	if _, found, _ := mcpcfg.Get(e.cursor, "off"); found {
		t.Fatal("off está desactivado")
	}
	if r := Sync(e.cls, "/bin/agentbus"); len(r.Added)+len(r.Updated)+len(r.Removed) != 0 {
		t.Fatalf("la segunda sincronización no debería cambiar nada: %+v", r)
	}
	// El binario cambió de sitio: se actualiza.
	if r := Sync(e.cls, "/nuevo/agentbus"); len(r.Updated) != 2 {
		t.Fatalf("actualización: %+v", r)
	}

	// Una definición rota no borra lo que ya está registrado.
	e.def(t, "ado", `{"command":`)
	if r := Sync(e.cls, "/nuevo/agentbus"); len(r.Removed) != 0 || len(r.Errors) != 1 {
		t.Fatalf("definición rota: %+v", r)
	}
	// Se borra de la biblioteca: desaparece de los clientes.
	os.Remove(filepath.Join(e.lib, "mcp", "ado.json"))
	if r := Sync(e.cls, "/nuevo/agentbus"); len(r.Removed) != 2 {
		t.Fatalf("eliminación: %+v", r)
	}
	if _, found, _ := mcpcfg.Get(e.codex, "ado"); found {
		t.Fatal("ado debería haberse quitado de codex")
	}
}

func TestSyncRespectsManualConfig(t *testing.T) {
	e := setup(t)
	os.WriteFile(e.cursor.Path, []byte(`{"mcpServers":{"ado":{"command":"npx","args":["mio"]}}}`), 0o644)
	e.def(t, "ado", `{"command":"npx","args":["-y","@azure-devops/mcp"]}`)
	r := Sync(e.cls, "/bin/agentbus")
	if len(r.Conflicts) != 1 || !strings.Contains(r.Conflicts[0], "cursor") {
		t.Fatalf("debería haber un conflicto en cursor: %+v", r)
	}
	got, _, _ := mcpcfg.Get(e.cursor, "ado")
	if got.Args[0] != "mio" {
		t.Fatal("se pisó la configuración manual")
	}
	// Una entrada nuestra que alguien modificó no se borra al quitarla de la biblioteca.
	mcpcfg.Put(e.codex, "ado", mcpcfg.Server{Command: "editado"})
	os.Remove(filepath.Join(e.lib, "mcp", "ado.json"))
	r = Sync(e.cls, "/bin/agentbus")
	if len(r.Removed) != 0 || len(r.Conflicts) != 1 {
		t.Fatalf("modificada a mano: %+v", r)
	}
	if _, found, _ := mcpcfg.Get(e.codex, "ado"); !found {
		t.Fatal("se borró una entrada modificada a mano")
	}
}

func TestRemoveAll(t *testing.T) {
	e := setup(t)
	e.def(t, "ado", `{"command":"npx"}`)
	Sync(e.cls, "/bin/agentbus")
	if r := RemoveAll(e.cls); len(r.Removed) != 2 {
		t.Fatalf("%+v", r)
	}
	if len(Status()) != 0 {
		t.Fatal("el manifiesto debería quedar vacío")
	}
}

func TestValidate(t *testing.T) {
	e := setup(t)
	bad := map[string]string{
		"agentbus": `{"command":"x"}`,
		"ambos":    `{"command":"x","url":"https://x"}`,
		"ninguno":  `{}`,
		"remoto":   `{"url":"https://x","headers":{"Authorization":"Bearer ${secret:T}"}}`,
		"marcador": `{"command":"x","args":["${foo}"]}`,
	}
	for name, body := range bad {
		e.def(t, name, body)
	}
	defs, broken, errs := Load()
	if len(defs) != 0 || len(errs) != len(bad) || len(broken) != len(bad) {
		t.Fatalf("defs=%v errs=%v", defs, errs)
	}
}

func TestResolve(t *testing.T) {
	e := setup(t)
	e.def(t, "svc", `{"command":"npx","args":["${env:ORG|defecto}","--team","${env:TEAM}"],"env":{"TOKEN":"Bearer ${secret:SVC_TOKEN}"}}`)
	d, err := Get("svc")
	if err != nil {
		t.Fatal(err)
	}
	envs, secs := d.Refs()
	if strings.Join(envs, ",") != "TEAM" || strings.Join(secs, ",") != "SVC_TOKEN" {
		t.Fatalf("refs: %v %v", envs, secs)
	}
	if _, err := d.Resolve(); err == nil || !strings.Contains(err.Error(), "TEAM") {
		t.Fatalf("debería faltar TEAM: %v", err)
	}
	t.Setenv("TEAM", "core")
	if _, err := d.Resolve(); err == nil || !strings.Contains(err.Error(), "agentbus secrets set SVC_TOKEN") {
		t.Fatalf("debería faltar el secreto: %v", err)
	}
	if _, err := secrets.Set("SVC_TOKEN", "s3cr3t"); err != nil {
		t.Fatal(err)
	}
	srv, err := d.Resolve()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(srv.Args, " ") != "defecto --team core" || srv.Env["TOKEN"] != "Bearer s3cr3t" {
		t.Fatalf("%+v", srv)
	}
	// Lo que se escribe en los clientes nunca lleva el secreto.
	if entry := d.Entry("/bin/agentbus"); strings.Contains(strings.Join(entry.Args, " "), "s3cr3t") || entry.Env != nil {
		t.Fatalf("%+v", entry)
	}
}
