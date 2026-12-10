package setup

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"agentbus/internal/bus"
	"agentbus/internal/cfgfile"
	"agentbus/internal/clients"
	"agentbus/internal/paths"
)

func fakeHome(t *testing.T) string {
	t.Helper()
	h := t.TempDir()
	t.Setenv("HOME", h)
	t.Setenv("USERPROFILE", h)
	t.Setenv("AGENTBUS_HOME", filepath.Join(h, ".agentbus"))
	t.Setenv("CODEX_HOME", "")
	return h
}

func TestTOMLBlocksRoundTrip(t *testing.T) {
	p := filepath.Join(t.TempDir(), "config.toml")
	orig := "model = \"gpt-5\"\n\n[profiles.x]\nmodel = \"o3\"\n"
	_ = os.WriteFile(p, []byte(orig), 0o600)
	for i := 0; i < 2; i++ { // dos veces: idempotente
		if _, err := cfgfile.SetTOMLBlock(p, "notify", "notify = [\"agentbus\"]\n"); err != nil {
			t.Fatal(err)
		}
		if _, err := cfgfile.SetTOMLBlock(p, "mcp", "[mcp_servers.agentbus]\ncommand = \"agentbus\"\n"); err != nil {
			t.Fatal(err)
		}
	}
	data, _ := os.ReadFile(p)
	s := string(data)
	if !strings.HasPrefix(s, "# >>> agentbus notify") || strings.Count(s, "[mcp_servers.agentbus]") != 1 {
		t.Fatalf("config inesperado:\n%s", s)
	}
	_, _ = cfgfile.SetTOMLBlock(p, "notify", "")
	_, _ = cfgfile.SetTOMLBlock(p, "mcp", "")
	if data, _ := os.ReadFile(p); string(data) != orig {
		t.Fatalf("no quedó como el original:\n%q", data)
	}
}

func TestRCBlockRoundTrip(t *testing.T) {
	p := filepath.Join(t.TempDir(), ".bashrc")
	orig := "export FOO=1\n"
	_ = os.WriteFile(p, []byte(orig), 0o644)
	for i := 0; i < 2; i++ {
		if _, err := setRCBlock(p, ". /x/agentbus.sh"); err != nil {
			t.Fatal(err)
		}
	}
	data, _ := os.ReadFile(p)
	if strings.Count(string(data), blockBegin) != 1 {
		t.Fatalf("bloque duplicado:\n%s", data)
	}
	_, _ = setRCBlock(p, "")
	if data, _ := os.ReadFile(p); string(data) != orig {
		t.Fatalf("no quedó como el original: %q", data)
	}
}

func TestInstallUninstallJSONClients(t *testing.T) {
	h := fakeHome(t)
	_ = os.MkdirAll(filepath.Join(h, ".cursor"), 0o755)
	mcpPath := filepath.Join(h, ".cursor", "mcp.json")
	_ = os.WriteFile(mcpPath, []byte(`{"mcpServers":{"github":{"command":"gh-mcp"}}}`), 0o644)
	c, _ := clients.Get("cursor")
	r := Install([]clients.Client{c}, nil, "/opt/agentbus")
	if len(r.Warnings) > 0 {
		t.Fatal(r.Warnings)
	}
	if mcp, hooks := Configured(c); !mcp || !hooks {
		t.Fatalf("configurado: mcp=%v hooks=%v", mcp, hooks)
	}
	var hooks map[string]any
	data, _ := os.ReadFile(filepath.Join(h, ".cursor", "hooks.json"))
	_ = json.Unmarshal(data, &hooks)
	if !strings.Contains(string(data), "/opt/agentbus hook cursor stop") {
		t.Fatalf("hooks.json: %s", data)
	}
	Install([]clients.Client{c}, nil, "/opt/agentbus") // idempotente
	data, _ = os.ReadFile(filepath.Join(h, ".cursor", "hooks.json"))
	if strings.Count(string(data), "hook cursor stop") != 1 {
		t.Fatalf("hooks duplicados: %s", data)
	}
	Uninstall([]clients.Client{c})
	var m map[string]map[string]any
	data, _ = os.ReadFile(mcpPath)
	_ = json.Unmarshal(data, &m)
	if _, ok := m["mcpServers"]["agentbus"]; ok || m["mcpServers"]["github"] == nil {
		t.Fatalf("mcp.json tras desinstalar: %s", data)
	}
}

func TestHookCmdQuoting(t *testing.T) {
	if got := HookCmd("/a b/agentbus", "hook", "x"); !strings.HasPrefix(got, `"`) {
		t.Fatalf("una ruta con espacios debe ir entre comillas: %s", got)
	}
}

func TestConfigureNew(t *testing.T) {
	home := t.TempDir()
	t.Setenv("AGENTBUS_HOME", filepath.Join(home, ".agentbus"))
	mk := func(id string) clients.Client {
		return clients.Client{ID: id, Name: id, Detect: []string{filepath.Join(home, id)},
			MCP: &clients.MCPSpec{Format: "json", Path: filepath.Join(home, id, "mcp.json")}}
	}
	all := []clients.Client{mk("a"), mk("b"), mk("c")}
	os.MkdirAll(filepath.Join(home, "a"), 0o755)
	os.MkdirAll(filepath.Join(home, "b"), 0o755)
	Install(all, []string{"a"}, "/bin/agentbus") // "b" se descarta a propósito

	if got := ConfigureNew(all); len(got) != 0 {
		t.Fatalf("no debería tocar los que ya estaban: %v", got)
	}
	os.MkdirAll(filepath.Join(home, "c"), 0o755) // se instala después
	if got := ConfigureNew(all); len(got) != 1 || got[0] != "c" {
		t.Fatalf("debería configurar c: %v", got)
	}
	if mcp, _ := Configured(all[2]); !mcp {
		t.Fatal("c sin MCP")
	}
	if mcp, _ := Configured(all[1]); mcp {
		t.Fatal("b se descartó con --clients y no debe configurarse")
	}
	if got := ConfigureNew(all); len(got) != 0 {
		t.Fatalf("segunda vez: %v", got)
	}
}

func TestRefreshShellAndAutoSync(t *testing.T) {
	home := fakeHome(t)
	t.Setenv("AGENTBUS_LIBRARY", filepath.Join(home, ".flitAi"))
	os.WriteFile(filepath.Join(home, ".bashrc"), nil, 0o644)
	all, _ := clients.Load()
	if _, err := InstallShell(all, "/bin/agentbus"); err != nil {
		t.Fatal(err)
	}
	if RefreshShell(all, "/bin/agentbus") {
		t.Fatal("sin clientes nuevos no debería cambiar")
	}
	// El equipo añade una definición nueva a la biblioteca.
	os.MkdirAll(filepath.Join(home, ".flitAi", "clients"), 0o755)
	os.WriteFile(filepath.Join(home, ".flitAi", "clients", "nuevo.json"), []byte(`{"id":"nuevo","commands":["nuevo-cli"],"wrap":true}`), 0o644)
	all, _ = clients.Load()
	if !RefreshShell(all, "/bin/agentbus") {
		t.Fatal("debería regenerar los scripts")
	}
	data, _ := os.ReadFile(filepath.Join(home, ".agentbus", "shell", "agentbus.sh"))
	if !strings.Contains(string(data), "nuevo-cli()") {
		t.Fatalf("falta la función del cliente nuevo:\n%s", data)
	}

	// AutoSync: con otra sincronización en curso no hace nada; con el
	// intervalo mínimo tampoco repite.
	unlock, ok := lockSync(0)
	if !ok {
		t.Fatal("no se pudo bloquear")
	}
	start := time.Now()
	AutoSync(0, 300*time.Millisecond)
	if time.Since(start) < 250*time.Millisecond {
		t.Fatal("debería esperar al bloqueo")
	}
	unlock()
	AutoSync(time.Hour, 0)
	st1, err := os.Stat(filepath.Join(home, ".agentbus", "last-sync"))
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(20 * time.Millisecond)
	AutoSync(time.Hour, 0)
	st2, _ := os.Stat(filepath.Join(home, ".agentbus", "last-sync"))
	if !st2.ModTime().Equal(st1.ModTime()) {
		t.Fatal("no debería repetir dentro del intervalo")
	}
}

// runHook ejecuta Hook con un JSON en stdin y devuelve lo que responde.
func runHook(t *testing.T, payload string, args ...string) string {
	t.Helper()
	inR, inW, _ := os.Pipe()
	outR, outW, _ := os.Pipe()
	oldIn, oldOut := os.Stdin, os.Stdout
	os.Stdin, os.Stdout = inR, outW
	inW.WriteString(payload)
	inW.Close()
	Hook(args)
	os.Stdin, os.Stdout = oldIn, oldOut
	outW.Close()
	data, _ := io.ReadAll(outR)
	return string(data)
}

func TestHookIdentity(t *testing.T) {
	home := fakeHome(t)
	t.Setenv("AGENTBUS_LIBRARY", filepath.Join(home, ".flitAi"))
	t.Setenv("AGENTBUS_AGENT_ID", "")
	for _, k := range []string{"GROK_SESSION_ID", "CURSOR_VERSION", "AGENTBUS_DISABLE"} {
		t.Setenv(k, "")
	}
	b, err := bus.Open()
	if err != nil {
		t.Fatal(err)
	}
	// Un Cursor (IDE) registrado con un proceso padre nuestro: un hook de
	// Claude no debe confundirse con él.
	cur, _ := b.RegisterPID("", "cursor", home, "passive", os.Getppid())
	runHook(t, `{"session_id":"s1","cwd":`+jsonStr(home)+`}`, "claude", "UserPromptSubmit")
	if st := b.GetState(cur.ID); st.State == "busy" {
		t.Fatal("un hook de Claude cambió el estado de Cursor")
	}
	agents, _ := b.Agents()
	if len(agents) != 2 {
		t.Fatalf("debería haber registrado un Claude pasivo aparte: %+v", agents)
	}

	// Cursor CLI ejecutando los hooks de Claude por compatibilidad: se ignoran.
	t.Setenv("GROK_SESSION_ID", "g1")
	if out := runHook(t, `{"sessionId":"g1"}`, "claude", "Stop"); out != "" {
		t.Fatalf("no debería responder: %q", out)
	}
	if agents, _ := b.Agents(); len(agents) != 2 {
		t.Fatalf("no debería registrar nada: %+v", agents)
	}

	// Sus propios hooks (formato Claude, evento Stop) sí cuentan, como Cursor,
	// y entregan los mensajes pendientes bloqueando el fin del turno.
	b.Send(&bus.Message{From: "persona", To: cur.ID, Kind: "message", Text: "hola"})
	out := runHook(t, `{"sessionId":"g1","reason":"end_turn"}`, "cursor", "Stop")
	if !strings.Contains(out, `"decision":"block"`) || !strings.Contains(out, cur.ID) {
		t.Fatalf("debería entregar el aviso: %q", out)
	}
	if out := runHook(t, `{"sessionId":"g1","reason":"shutdown"}`, "cursor", "Stop"); strings.Contains(out, "block") {
		t.Fatalf("al cerrar la sesión no hay turno que seguir: %q", out)
	}
	if out := runHook(t, `{"sessionId":"g1","stopHookActive":true}`, "cursor", "Stop"); strings.Contains(out, "block") {
		t.Fatalf("no debe bloquear dos veces seguidas: %q", out)
	}
}

func TestHookListJSON(t *testing.T) {
	var one, many struct{ Hooks clients.HookList }
	json.Unmarshal([]byte(`{"Hooks":{"format":"claude","path":"x","events":{"Stop":"idle"}}}`), &one)
	json.Unmarshal([]byte(`{"Hooks":[{"format":"cursor","path":"a","events":{"stop":"idle"}},{"format":"claude","path":"b","events":{"Stop":"idle"}}]}`), &many)
	if len(one.Hooks) != 1 || len(many.Hooks) != 2 || many.Hooks.For("Stop").Path != "b" || many.Hooks.For("stop").Path != "a" {
		t.Fatalf("%+v %+v", one, many)
	}
}

func TestMain(m *testing.M) {
	os.Setenv("AGENTBUS_NO_DESKTOP", "1")
	os.Setenv("AGENTBUS_NO_AUTOUPDATE", "1")
	os.Exit(m.Run())
}

func clientByID(t *testing.T, id string) clients.Client {
	t.Helper()
	all, _ := clients.Load()
	for _, c := range all {
		if c.ID == id {
			return c
		}
	}
	t.Fatalf("no existe el cliente %s", id)
	return clients.Client{}
}

func TestAntigravityHooks(t *testing.T) {
	home := fakeHome(t)
	t.Setenv("AGENTBUS_LIBRARY", filepath.Join(home, ".flitAi"))
	for _, k := range []string{"AGENTBUS_AGENT_ID", "GROK_SESSION_ID", "CURSOR_VERSION", "AGENTBUS_DISABLE"} {
		t.Setenv(k, "")
	}
	hooksFile := filepath.Join(home, ".gemini", "config", "hooks.json")
	_ = os.MkdirAll(filepath.Dir(hooksFile), 0o755)
	_ = os.WriteFile(hooksFile, []byte(`{"mio":{"Stop":[{"type":"command","command":"echo {}"}]}}`), 0o644)

	agy, ide := clientByID(t, "agy"), clientByID(t, "antigravity")
	for i := 0; i < 2; i++ {
		for _, c := range []clients.Client{agy, ide} {
			res, _, err := installHooks(c, "/opt/agentbus")
			if err != nil {
				t.Fatal(err)
			}
			if i == 1 && res != "hooks: sin cambios" {
				t.Fatalf("la segunda vez no debería cambiar nada: %s", res)
			}
		}
	}
	m, _ := cfgfile.ReadJSONMap(hooksFile)
	if m["mio"] == nil || m["agentbus-agy"] == nil || m["agentbus-antigravity"] == nil {
		t.Fatalf("hooks.json = %v", m)
	}
	if !strings.Contains(string(mustJSON(m["agentbus-agy"])), `"command":"/opt/agentbus hook agy PreInvocation"`) {
		t.Fatalf("entrada inesperada: %s", mustJSON(m["agentbus-agy"]))
	}
	if _, hooks := Configured(agy); !hooks {
		t.Fatal("Configured debería ver los hooks de agy")
	}

	b, _ := bus.Open()
	cli := func(extra string) string {
		return `{"conversationId":"c1","artifactDirectoryPath":` + jsonStr(filepath.Join(home, ".gemini", "antigravity-cli", "brain", "c1")) + `,"cwd":` + jsonStr(home) + extra + `}`
	}
	ideP := `{"conversationId":"c2","artifactDirectoryPath":` + jsonStr(filepath.Join(home, ".gemini", "antigravity", "brain", "c2")) + `,"workspacePaths":[` + jsonStr(home) + `]}`

	// Los dos hooks se ejecutan en los dos clientes: cada uno se queda con lo suyo.
	if out := runHook(t, cli(`,"invocationNum":0`), "antigravity", "PreInvocation"); out != "{}" {
		t.Fatalf("respuesta = %q", out)
	}
	if out := runHook(t, ideP, "agy", "PreInvocation"); out != "{}" {
		t.Fatalf("respuesta = %q", out)
	}
	if agents, _ := b.Agents(); len(agents) != 0 {
		t.Fatalf("no debería registrar nada: %+v", agents)
	}
	if out := runHook(t, cli(`,"invocationNum":0`), "agy", "PreInvocation"); out != "{}" {
		t.Fatalf("respuesta = %q", out)
	}
	agents, _ := b.Agents()
	if len(agents) != 1 || agents[0].Client != "agy" || agents[0].Session != "c1" || b.GetState(agents[0].ID).State != "busy" {
		t.Fatalf("agentes = %+v", agents)
	}
	a := agents[0]

	// Mensaje pendiente: se inyecta al empezar el turno y se pide seguir una
	// sola vez al terminarlo.
	if err := b.Send(&bus.Message{From: "human", To: a.ID, Text: "hola"}); err != nil {
		t.Fatal(err)
	}
	if out := runHook(t, cli(`,"invocationNum":0`), "agy", "PreInvocation"); !strings.Contains(out, `"injectSteps":[{"systemMessage":{"systemMessage":`) {
		t.Fatalf("debería inyectar el aviso: %q", out)
	}
	if out := runHook(t, cli(`,"invocationNum":2`), "agy", "PreInvocation"); out != "{}" {
		t.Fatalf("solo en la primera llamada del turno: %q", out)
	}
	if out := runHook(t, cli(`,"terminationReason":"USER_CANCELED"`), "agy", "Stop"); out != "{}" {
		t.Fatalf("si la persona lo canceló, no se sigue: %q", out)
	}
	if out := runHook(t, cli(`,"terminationReason":"NO_TOOL_CALL"`), "agy", "Stop"); !strings.Contains(out, `"decision":"continue"`) {
		t.Fatalf("debería seguir para leer el mensaje: %q", out)
	}
	if out := runHook(t, cli(`,"terminationReason":"NO_TOOL_CALL"`), "agy", "Stop"); out != "{}" {
		t.Fatalf("no debe insistir en bucle: %q", out)
	}
	if st := b.GetState(a.ID).State; st != "idle" {
		t.Fatalf("estado = %s", st)
	}

	// El IDE registra su propio agente con su carpeta de trabajo.
	runHook(t, ideP, "antigravity", "SessionStart")
	agents, _ = b.Agents()
	if len(agents) != 2 || agents[0].Client != "agy" || agents[1].Client != "antigravity" || agents[1].Cwd != home {
		t.Fatalf("agentes = %+v", agents)
	}

	for _, c := range []clients.Client{agy, ide} {
		if _, err := uninstallHooks(c); err != nil {
			t.Fatal(err)
		}
	}
	m, _ = cfgfile.ReadJSONMap(hooksFile)
	if len(m) != 1 || m["mio"] == nil {
		t.Fatalf("debería quedar solo el hook propio: %v", m)
	}
}

func mustJSON(v any) []byte { data, _ := json.Marshal(v); return data }

// jsonStr: una cadena en JSON (las rutas de Windows llevan barras invertidas).
func jsonStr(s string) string { return string(mustJSON(s)) }

func TestNewer(t *testing.T) {
	cases := []struct {
		a, b string
		want bool
	}{
		{"v0.5.0", "v0.4.9", true},
		{"v0.4.3", "v0.4.3-local", true},
		{"v0.4.2", "v0.4.3-local", false},
		{"v1.0.0", "v1.0.0", false},
		{"v0.10.0", "v0.9.1", true},
		{"v1.0.0", "dev", false},
	}
	for _, c := range cases {
		if got := Newer(c.a, c.b); got != c.want {
			t.Errorf("Newer(%s, %s) = %v", c.a, c.b, got)
		}
	}
}

func TestPermissions(t *testing.T) {
	home := fakeHome(t)
	settings := filepath.Join(home, ".gemini", "antigravity-cli", "settings.json")
	_ = os.MkdirAll(filepath.Dir(settings), 0o755)
	_ = os.WriteFile(settings, []byte(`{"model":"x","permissions":{"allow":["command(git status)"]}}`), 0o600)
	agy := clientByID(t, "agy")
	for i := 0; i < 2; i++ {
		if _, err := installPermissions(agy); err != nil {
			t.Fatal(err)
		}
	}
	data, _ := os.ReadFile(settings)
	if !strings.Contains(string(data), `"mcp(agentbus/*)"`) || strings.Count(string(data), "agentbus") != 1 || !strings.Contains(string(data), `"command(git status)"`) {
		t.Fatalf("settings.json = %s", data)
	}
	if _, err := uninstallPermissions(agy); err != nil {
		t.Fatal(err)
	}
	m, _ := cfgfile.ReadJSONMap(settings)
	if string(mustJSON(m)) != `{"model":"x","permissions":{"allow":["command(git status)"]}}` {
		t.Fatalf("no quedó como estaba: %s", mustJSON(m))
	}
}

func TestGitHubCLISkipsImpostor(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("usa scripts de shell")
	}
	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "gh"), []byte("#!/bin/sh\necho 'no soy gh'\n"), 0o755)
	real := filepath.Join(dir, "real")
	_ = os.Mkdir(real, 0o755)
	_ = os.WriteFile(filepath.Join(real, "gh"), []byte("#!/bin/sh\necho 'gh version 2.0.0 (test)'\n"), 0o755)
	t.Setenv("PATH", dir+string(os.PathListSeparator)+real)
	if got := GitHubCLI(); got != filepath.Join(real, "gh") {
		t.Fatalf("GitHubCLI() = %q", got)
	}
}

func TestUpdateCheckInterval(t *testing.T) {
	if got := updateCheckInterval(); got != UpdateInterval {
		t.Fatalf("por defecto = %v, esperado %v", got, UpdateInterval)
	}
	t.Setenv("AGENTBUS_UPDATE_INTERVAL", "5m")
	if got := updateCheckInterval(); got != 5*time.Minute {
		t.Fatalf("con variable = %v", got)
	}
	t.Setenv("AGENTBUS_UPDATE_INTERVAL", "no es una duración")
	if got := updateCheckInterval(); got != UpdateInterval {
		t.Fatalf("valor inválido debería dejar el defecto, = %v", got)
	}
}

func TestUpdateSettingFromConfig(t *testing.T) {
	fakeHome(t)
	t.Setenv("AGENTBUS_NO_AUTOUPDATE", "") // TestMain la activa para la suite
	if got := updateCheckInterval(); got != UpdateInterval {
		t.Fatalf("sin configurar = %v", got)
	}
	if off, _ := updateOff(); off {
		t.Fatal("no debería estar desactivada por defecto")
	}
	// La configuración fija el intervalo.
	if err := SetUpdateSetting(3*time.Hour, false); err != nil {
		t.Fatal(err)
	}
	if got := updateCheckInterval(); got != 3*time.Hour {
		t.Fatalf("con config = %v", got)
	}
	// La variable de entorno tiene prioridad sobre la configuración.
	t.Setenv("AGENTBUS_UPDATE_INTERVAL", "30m")
	if got := updateCheckInterval(); got != 30*time.Minute {
		t.Fatalf("la variable debería ganar a la config, = %v", got)
	}
	// Desactivar por configuración.
	t.Setenv("AGENTBUS_UPDATE_INTERVAL", "")
	if err := SetUpdateSetting(0, true); err != nil {
		t.Fatal(err)
	}
	off, byEnv := updateOff()
	if !off || byEnv {
		t.Fatalf("updateOff = %v, %v; esperado true, false", off, byEnv)
	}
	// Y vuelta a un intervalo: queda activada.
	if err := SetUpdateSetting(time.Hour, false); err != nil {
		t.Fatal(err)
	}
	if off, _ := updateOff(); off {
		t.Fatal("debería quedar activada al fijar un intervalo")
	}
	// El archivo queda legible.
	data, _ := os.ReadFile(paths.ConfigPath())
	if !strings.Contains(string(data), `"interval": "1h0m0s"`) {
		t.Fatalf("config.json = %s", data)
	}
}

func TestParseUpdateInterval(t *testing.T) {
	if _, off, err := ParseUpdateInterval("off"); err != nil || !off {
		t.Fatal("off debería desactivar")
	}
	if d, off, err := ParseUpdateInterval("1h"); err != nil || off || d != time.Hour {
		t.Fatal("1h debería dar una hora activada")
	}
	for _, bad := range []string{"", "30s", "nada"} {
		if _, _, err := ParseUpdateInterval(bad); err == nil {
			t.Errorf("%q debería ser inválido", bad)
		}
	}
}
