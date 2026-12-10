// Package mcpcfg lee y escribe entradas de servidores MCP en la configuración
// de cada cliente, según el formato que declara su definición (clients.MCPSpec):
//
//	json        objeto {key: {nombre: entrada}} en un archivo (Cursor, Antigravity...)
//	codex-toml  tabla [mcp_servers.nombre] dentro de un bloque marcado de config.toml
//	command     comandos del propio cliente para añadir y quitar (Claude Code),
//	            y un JSON donde leer lo que hay configurado
package mcpcfg

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"

	"agentbus/internal/cfgfile"
	"agentbus/internal/clients"
	"agentbus/internal/paths"
)

// Server es un servidor MCP en forma neutra: local (Command) o remoto (URL).
type Server struct {
	Command string            `json:"command,omitempty"`
	Args    []string          `json:"args,omitempty"`
	Env     map[string]string `json:"env,omitempty"`
	URL     string            `json:"url,omitempty"`
	Headers map[string]string `json:"headers,omitempty"`
}

func (s Server) Remote() bool { return s.URL != "" }

// Equal compara dos servidores (vacío y ausente cuentan igual).
func (s Server) Equal(o Server) bool {
	return s.Command == o.Command && slices.Equal(s.Args, o.Args) && maps.Equal(s.Env, o.Env) &&
		s.URL == o.URL && maps.Equal(s.Headers, o.Headers)
}

// NameRe son los nombres válidos de servidor (claves seguras en JSON y TOML).
var NameRe = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

func key(s *clients.MCPSpec) string {
	if s.Key != "" {
		return s.Key
	}
	return "mcpServers"
}

func urlKey(s *clients.MCPSpec) string {
	if s.URLKey != "" {
		return s.URLKey
	}
	return "url"
}

// Target identifica dónde vive la configuración: dos clientes pueden compartir
// archivo (p. ej. Antigravity CLI e IDE).
func Target(s *clients.MCPSpec, clientID string) string {
	if s.Format == "command" {
		return "command:" + clientID
	}
	return s.Format + ":" + paths.Expand(s.Path)
}

// Where describe para las personas dónde queda la configuración.
func Where(s *clients.MCPSpec) string {
	if s.Format == "command" && len(s.Add) > 0 {
		return strings.Join(s.Add[:min(len(s.Add), 3)], " ")
	}
	return paths.Expand(s.Path)
}

func toEntry(s *clients.MCPSpec, srv Server) map[string]any {
	e := map[string]any{}
	if srv.Remote() {
		if s.Typed {
			e["type"] = "http"
		}
		e[urlKey(s)] = srv.URL
		if len(srv.Headers) > 0 {
			e["headers"] = srv.Headers
		}
		return e
	}
	if s.Typed {
		e["type"] = "stdio"
	}
	e["command"] = srv.Command
	if len(srv.Args) > 0 {
		e["args"] = srv.Args
	}
	if len(srv.Env) > 0 {
		e["env"] = srv.Env
	}
	return e
}

func strMap(v any) map[string]string {
	m, _ := v.(map[string]any)
	if len(m) == 0 {
		return nil
	}
	out := map[string]string{}
	for k, x := range m {
		out[k] = fmt.Sprint(x)
	}
	return out
}

// FromEntry interpreta una entrada JSON de cualquier cliente.
func FromEntry(v any) Server {
	m, _ := v.(map[string]any)
	var s Server
	s.Command, _ = m["command"].(string)
	if list, ok := m["args"].([]any); ok {
		for _, a := range list {
			s.Args = append(s.Args, fmt.Sprint(a))
		}
	}
	s.Env = strMap(m["env"])
	for _, k := range []string{"url", "serverUrl", "httpUrl"} {
		if u, ok := m[k].(string); ok && u != "" {
			s.URL = u
			break
		}
	}
	s.Headers = strMap(m["headers"])
	return s
}

// ---------- lectura ----------

// List devuelve todos los servidores configurados en el cliente (a nivel de usuario).
func List(s *clients.MCPSpec) (map[string]Server, error) {
	out := map[string]Server{}
	switch s.Format {
	case "json", "command":
		m, err := cfgfile.ReadJSONMap(paths.Expand(s.Path))
		if err != nil {
			return nil, err
		}
		servers, _ := m[key(s)].(map[string]any)
		for name, v := range servers {
			out[name] = FromEntry(v)
		}
	case "codex-toml":
		data, _ := os.ReadFile(paths.Expand(s.Path))
		for _, m := range tomlTableRe.FindAllStringSubmatch(string(data), -1) {
			name := strings.Trim(m[1], `"'`)
			if strings.Contains(name, ".") {
				continue // subtabla, p. ej. mcp_servers.x.env
			}
			out[name] = parseTOMLServer(string(data), name)
		}
	}
	return out, nil
}

// ListProjects devuelve los servidores definidos por proyecto en el mismo
// archivo (Claude Code guarda los de ámbito "local" en ~/.claude.json), que
// tienen prioridad sobre los globales del mismo nombre.
func ListProjects(s *clients.MCPSpec) (map[string]map[string]Server, error) {
	out := map[string]map[string]Server{}
	if s.ProjectsKey == "" || (s.Format != "json" && s.Format != "command") {
		return out, nil
	}
	m, err := cfgfile.ReadJSONMap(paths.Expand(s.Path))
	if err != nil {
		return nil, err
	}
	projects, _ := m[s.ProjectsKey].(map[string]any)
	for dir, v := range projects {
		pm, _ := v.(map[string]any)
		servers, _ := pm[key(s)].(map[string]any)
		for name, e := range servers {
			if out[dir] == nil {
				out[dir] = map[string]Server{}
			}
			out[dir][name] = FromEntry(e)
		}
	}
	return out, nil
}

// Get lee la entrada name del cliente.
func Get(s *clients.MCPSpec, name string) (Server, bool, error) {
	switch s.Format {
	case "json", "command":
		m, err := cfgfile.ReadJSONMap(paths.Expand(s.Path))
		if err != nil {
			return Server{}, false, err
		}
		servers, _ := m[key(s)].(map[string]any)
		v, ok := servers[name]
		if !ok {
			return Server{}, false, nil
		}
		return FromEntry(v), true, nil
	case "codex-toml":
		data, err := os.ReadFile(paths.Expand(s.Path))
		if err != nil {
			return Server{}, false, nil
		}
		if !tomlHasTable(string(data), name) {
			return Server{}, false, nil
		}
		return parseTOMLServer(string(data), name), true, nil
	}
	return Server{}, false, fmt.Errorf("formato MCP desconocido %q", s.Format)
}

// ---------- escritura ----------

// Put crea o reemplaza la entrada name. Devuelve si cambió algo.
func Put(s *clients.MCPSpec, name string, srv Server) (bool, error) {
	if !NameRe.MatchString(name) {
		return false, fmt.Errorf("nombre de servidor MCP inválido %q (letras, números, - y _)", name)
	}
	switch s.Format {
	case "json":
		path := paths.Expand(s.Path)
		m, err := cfgfile.ReadJSONMap(path)
		if err != nil {
			return false, err
		}
		servers := cfgfile.Child(m, key(s))
		if v, ok := servers[name]; ok && FromEntry(v).Equal(srv) {
			return false, nil
		}
		servers[name] = toEntry(s, srv)
		return true, cfgfile.WriteJSONMap(path, m)
	case "codex-toml":
		path := paths.Expand(s.Path)
		marker := tomlMarker(name)
		if _, ours := cfgfile.TOMLBlock(path, marker); !ours {
			data, _ := os.ReadFile(path)
			if tomlHasTable(string(data), name) {
				return false, fmt.Errorf("%s ya tiene [mcp_servers.%s] fuera de agentbus", path, name)
			}
		}
		return cfgfile.SetTOMLBlock(path, marker, renderTOML(name, srv))
	case "command":
		cur, found, err := Get(s, name)
		if err != nil {
			return false, err
		}
		if found && cur.Equal(srv) {
			return false, nil
		}
		if found {
			if err := run(s.Remove, name, nil); err != nil {
				return false, err
			}
		}
		data, _ := json.Marshal(toEntry(s, srv))
		return true, run(s.Add, name, data)
	}
	return false, fmt.Errorf("formato MCP desconocido %q", s.Format)
}

// Delete quita la entrada name. Devuelve si existía.
func Delete(s *clients.MCPSpec, name string) (bool, error) {
	switch s.Format {
	case "json":
		path := paths.Expand(s.Path)
		if !paths.Exists(path) {
			return false, nil
		}
		m, err := cfgfile.ReadJSONMap(path)
		if err != nil {
			return false, err
		}
		servers, _ := m[key(s)].(map[string]any)
		if _, ok := servers[name]; !ok {
			return false, nil
		}
		delete(servers, name)
		return true, cfgfile.WriteJSONMap(path, m)
	case "codex-toml":
		return cfgfile.SetTOMLBlock(paths.Expand(s.Path), tomlMarker(name), "")
	case "command":
		_, found, err := Get(s, name)
		if err != nil || !found {
			return false, err
		}
		return true, run(s.Remove, name, nil)
	}
	return false, nil
}

// run ejecuta una plantilla de comando. "{name}" es el nombre del servidor y
// "{json}" la entrada; si ningún argumento lleva "{json}", la entrada se pasa
// por la entrada estándar (p. ej. `claude mcp add-json <nombre> -`).
func run(tmpl []string, name string, entry []byte) error {
	if len(tmpl) == 0 {
		return fmt.Errorf("el cliente no define cómo hacerlo")
	}
	argv := make([]string, len(tmpl))
	usedJSON := false
	for i, a := range tmpl {
		if strings.Contains(a, "{json}") {
			usedJSON = true
			a = strings.ReplaceAll(a, "{json}", string(entry))
		}
		argv[i] = strings.ReplaceAll(a, "{name}", name)
	}
	bin, err := exec.LookPath(argv[0])
	if err != nil {
		return fmt.Errorf("no encuentro %s en el PATH", argv[0])
	}
	cmd := exec.Command(bin, argv[1:]...)
	if entry != nil && !usedJSON {
		cmd.Stdin = bytes.NewReader(entry)
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s: %s", strings.Join(argv[:min(len(argv), 6)], " "), strings.TrimSpace(string(out)))
	}
	return nil
}

// ---------- TOML de Codex ----------

// tomlMarker es el nombre del bloque marcado. El de agentbus conserva el
// nombre histórico "mcp".
func tomlMarker(name string) string {
	if name == "agentbus" {
		return "mcp"
	}
	return "mcp:" + name
}

var tomlTableRe = regexp.MustCompile(`(?m)^\s*\[\s*mcp_servers\.([^\]\s]+)\s*\]`)

func tableHeader(name, sub string) *regexp.Regexp {
	q := regexp.QuoteMeta(name)
	s := ""
	if sub != "" {
		s = `\.` + regexp.QuoteMeta(sub)
	}
	return regexp.MustCompile(`(?m)^\s*\[\s*mcp_servers\.(?:` + q + `|"` + q + `"|'` + q + `')` + s + `\s*\]\s*$`)
}

func tomlHasTable(text, name string) bool { return tableHeader(name, "").MatchString(text) }

// tableBody devuelve las líneas de una tabla hasta la siguiente cabecera.
func tableBody(text, name, sub string) (string, bool) {
	loc := tableHeader(name, sub).FindStringIndex(text)
	if loc == nil {
		return "", false
	}
	rest := text[loc[1]:]
	if i := cfgfile.FirstTable.FindStringIndex(rest); i != nil {
		rest = rest[:i[0]]
	}
	return rest, true
}

var tomlKV = regexp.MustCompile(`(?m)^\s*("[^"]*"|'[^']*'|[A-Za-z0-9_-]+)\s*=\s*(.+?)\s*$`)

func tomlValue(v string) (any, bool) {
	if strings.HasPrefix(v, "'") && strings.HasSuffix(v, "'") && len(v) >= 2 {
		return v[1 : len(v)-1], true
	}
	if strings.HasPrefix(v, "{") { // tabla en línea sencilla: { a = "x", "b" = "y" }
		m := map[string]any{}
		inner := strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(v, "{"), "}"))
		if inner == "" {
			return m, true
		}
		for _, part := range strings.Split(inner, ",") {
			kv := tomlKV.FindStringSubmatch(strings.TrimSpace(part))
			if kv == nil {
				return nil, false
			}
			val, ok := tomlValue(kv[2])
			if !ok {
				return nil, false
			}
			m[strings.Trim(kv[1], `"'`)] = val
		}
		return m, true
	}
	var x any
	if err := json.Unmarshal([]byte(v), &x); err != nil {
		return nil, false
	}
	return x, true
}

func tomlPairs(body string) (map[string]any, bool) {
	out := map[string]any{}
	for _, line := range strings.Split(body, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		kv := tomlKV.FindStringSubmatch(line)
		if kv == nil {
			return nil, false
		}
		v, ok := tomlValue(kv[2])
		if !ok {
			return nil, false
		}
		out[strings.Trim(kv[1], `"'`)] = v
	}
	return out, true
}

// parseTOMLServer interpreta [mcp_servers.<name>] (y sus subtablas env y
// http_headers). Si no se entiende, devuelve un servidor que no coincide con
// ningún otro, para que se trate como configuración ajena.
func parseTOMLServer(text, name string) Server {
	unknown := Server{Command: "(no se pudo leer la configuración de Codex)"}
	body, ok := tableBody(text, name, "")
	if !ok {
		return unknown
	}
	kv, ok := tomlPairs(body)
	if !ok {
		return unknown
	}
	e := map[string]any{}
	for k, v := range kv {
		switch k {
		case "http_headers":
			e["headers"] = v
		default:
			e[k] = v
		}
	}
	for sub, dst := range map[string]string{"env": "env", "http_headers": "headers"} {
		if b, ok := tableBody(text, name, sub); ok {
			m, ok := tomlPairs(b)
			if !ok {
				return unknown
			}
			e[dst] = m
		}
	}
	return FromEntry(e)
}

func renderTOML(name string, srv Server) string {
	var b strings.Builder
	fmt.Fprintf(&b, "[mcp_servers.%s]\n", name)
	table := func(sub string, m map[string]string) {
		if len(m) == 0 {
			return
		}
		fmt.Fprintf(&b, "[mcp_servers.%s.%s]\n", name, sub)
		keys := make([]string, 0, len(m))
		for k := range m {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			fmt.Fprintf(&b, "%s = %s\n", cfgfile.TOMLString(k), cfgfile.TOMLString(m[k]))
		}
	}
	if srv.Remote() {
		fmt.Fprintf(&b, "url = %s\n", cfgfile.TOMLString(srv.URL))
		table("http_headers", srv.Headers)
		return b.String()
	}
	fmt.Fprintf(&b, "command = %s\n", cfgfile.TOMLString(srv.Command))
	if len(srv.Args) > 0 {
		args, _ := json.Marshal(srv.Args)
		fmt.Fprintf(&b, "args = %s\n", args)
	}
	table("env", srv.Env)
	return b.String()
}

// PackageOf identifica el paquete que lanza un servidor local (el primer
// argumento que no es una opción, sin versión): sirve para avisar de
// servidores duplicados con otro nombre.
func PackageOf(s Server) string {
	if s.Remote() {
		return s.URL
	}
	base := strings.TrimSuffix(filepath.Base(s.Command), filepath.Ext(s.Command))
	for _, a := range s.Args {
		if strings.HasPrefix(a, "-") {
			continue
		}
		if i := strings.LastIndex(a, "@"); i > 0 {
			a = a[:i]
		}
		return base + " " + a
	}
	return base
}
