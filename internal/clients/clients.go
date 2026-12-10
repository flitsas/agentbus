// Package clients carga las definiciones de clientes de IA. Cada cliente es un
// JSON declarativo: los incluidos vienen embebidos en el binario y se pueden
// añadir o sobrescribir sin recompilar dejando archivos en:
//
//	~/.agentbus/clients/*.json          (personales)
//	~/.agentbus/library/clients/*.json  (del equipo, si la biblioteca es un repo git)
//
// Un archivo con el mismo "id" que uno incluido lo reemplaza por completo.
package clients

import (
	"embed"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"

	"agentbus/internal/paths"
)

//go:embed builtin/*.json
var builtin embed.FS

type Passthrough struct {
	Flags       []string `json:"flags,omitempty"`
	Subcommands []string `json:"subcommands,omitempty"`
}

// MCPSpec indica cómo se configuran servidores MCP en el cliente (el de
// agentbus y los de la biblioteca, <biblioteca>/mcp/*.json):
//
//	format "json":       objeto {Key: {nombre: entrada}} en Path (Key = "mcpServers")
//	format "codex-toml": tabla [mcp_servers.nombre] en un config.toml
//	format "command":    comandos Add / Remove del propio cliente ("{name}" = nombre,
//	                     "{json}" = entrada; sin "{json}" la entrada va por stdin);
//	                     Path es el JSON donde leer lo que ya está configurado
type MCPSpec struct {
	Format      string   `json:"format"`
	Path        string   `json:"path,omitempty"`
	Key         string   `json:"key,omitempty"`
	URLKey      string   `json:"url_key,omitempty"`      // servidores remotos: "url" (por defecto) o "serverUrl"...
	Typed       bool     `json:"typed,omitempty"`        // añadir "type": "stdio" | "http" a la entrada
	ProjectsKey string   `json:"projects_key,omitempty"` // servidores por proyecto en el mismo archivo (Claude: "projects")
	Add         []string `json:"add,omitempty"`
	Remove      []string `json:"remove,omitempty"`
}

// HookSpec indica cómo instalar los hooks que informan del estado del agente.
// Events asocia cada evento del cliente a un estado: idle | busy | waiting |
// notification (decide según el contenido) | end (fin de sesión).
type HookSpec struct {
	Format string            `json:"format"` // claude | cursor | antigravity | codex-notify
	Path   string            `json:"path"`
	Events map[string]string `json:"events"`
	Allow  []string          `json:"allow,omitempty"` // permisos a añadir (formato claude)
}

// HookList admite en el JSON un objeto o una lista: un cliente puede tener
// varios motores con hooks distintos (p. ej. Cursor IDE y Cursor CLI).
type HookList []HookSpec

func (l *HookList) UnmarshalJSON(data []byte) error {
	t := strings.TrimSpace(string(data))
	switch {
	case t == "null":
		*l = nil
		return nil
	case strings.HasPrefix(t, "["):
		var list []HookSpec
		err := json.Unmarshal(data, &list)
		*l = list
		return err
	}
	var one HookSpec
	if err := json.Unmarshal(data, &one); err != nil {
		return err
	}
	*l = HookList{one}
	return nil
}

// For devuelve la especificación que maneja ese evento (o la primera).
func (l HookList) For(event string) HookSpec {
	for _, h := range l {
		if _, ok := h.Events[event]; ok {
			return h
		}
	}
	return l[0]
}

// Identify reconoce al cliente cuando ejecuta hooks de otro por compatibilidad
// (p. ej. Cursor CLI ejecuta los de ~/.claude/settings.json): variables de
// entorno que pone en sus hooks o campos propios de su JSON de entrada.
//
// Con "only", los hooks que no lo identifican no son suyos: sirve cuando dos
// clientes comparten el archivo de hooks (Antigravity CLI e IDE leen los dos
// ~/.gemini/config/hooks.json).
type Identify struct {
	Env             []string          `json:"env,omitempty"`
	Payload         []string          `json:"payload,omitempty"`          // campos que solo pone este cliente
	PayloadContains map[string]string `json:"payload_contains,omitempty"` // campo → texto que contiene su valor
	Only            bool              `json:"only,omitempty"`
}

// Matches indica si el hook lo está ejecutando este cliente.
func (i *Identify) Matches(payload map[string]any) bool {
	if i == nil {
		return false
	}
	for _, e := range i.Env {
		if os.Getenv(e) != "" {
			return true
		}
	}
	for _, k := range i.Payload {
		if _, ok := payload[k]; ok {
			return true
		}
	}
	for k, sub := range i.PayloadContains {
		if v, ok := payload[k].(string); ok && strings.Contains(strings.ToLower(v), strings.ToLower(sub)) {
			return true
		}
	}
	return false
}

// Rejects indica que el hook seguro que no es de este cliente.
func (i *Identify) Rejects(payload map[string]any) bool {
	return i != nil && i.Only && !i.Matches(payload)
}

// Permissions son reglas que agentbus añade a "permissions.allow" de un JSON
// de ajustes del cliente, para que use las herramientas de agentbus sin pedir
// permiso cada vez (p. ej. Antigravity CLI: "mcp(agentbus/*)").
type Permissions struct {
	Path  string   `json:"path"`
	Allow []string `json:"allow"`
}

// StartIdle: el cliente no lanza ningún hook al abrirse (Antigravity CLI espera
// a la primera conversación). agentbus lo da por libre tras unos segundos en
// silencio, solo si la carpeta está en su lista de confianza (TrustedKey del
// JSON TrustedPath): si no, lo primero que muestra es esa pregunta.
type StartIdle struct {
	TrustedPath string `json:"trusted_path,omitempty"`
	TrustedKey  string `json:"trusted_key,omitempty"`
}

// RuleTarget es un archivo de instrucciones globales del cliente (CLAUDE.md,
// AGENTS.md, GEMINI.md...). agentbus mantiene dentro un bloque marcado con el
// contenido de <biblioteca>/rules; el resto del archivo no se toca.
type RuleTarget struct {
	Path   string `json:"path"`
	Format string `json:"format,omitempty"` // markdown (por defecto)
}

type AgentTarget struct {
	Dir    string `json:"dir"`
	Format string `json:"format"` // markdown | antigravity
}

// ProjectSpec son las carpetas de proyecto del cliente, relativas a la raíz del
// repo. agentbus enlaza en ellas lo que haya en <proyecto>/.flitai.
type ProjectSpec struct {
	Skills []string      `json:"skills,omitempty"`
	Agents []AgentTarget `json:"agents,omitempty"`
	Slash  []string      `json:"slash_commands,omitempty"`
	Rules  []RuleDir     `json:"rules,omitempty"`
}

// RuleDir es una carpeta de reglas del proyecto: cada .flitai/rules/<n>.md se
// genera ahí con el frontmatter que espera el cliente.
type RuleDir struct {
	Dir    string `json:"dir"`
	Format string `json:"format,omitempty"` // markdown (copia) | claude | cursor (.mdc) | antigravity
}

type Client struct {
	ID          string        `json:"id"`
	Name        string        `json:"name"`
	Commands    []string      `json:"commands,omitempty"`
	Detect      []string      `json:"detect,omitempty"`
	Wrap        bool          `json:"wrap,omitempty"`
	Passthrough Passthrough   `json:"passthrough,omitempty"`
	Delivery    string        `json:"delivery,omitempty"`
	MCP         *MCPSpec      `json:"mcp,omitempty"`
	Hooks       HookList      `json:"hooks,omitempty"`
	Identify    *Identify     `json:"identify,omitempty"`
	Permissions *Permissions  `json:"permissions,omitempty"`
	StartIdle   *StartIdle    `json:"start_idle,omitempty"`
	Skills      []string      `json:"skills,omitempty"`
	Agents      []AgentTarget `json:"agents,omitempty"`
	Slash       []string      `json:"slash_commands,omitempty"` // directorios de comandos /slash (archivos .md)
	Rules       []RuleTarget  `json:"rules,omitempty"`
	Project     *ProjectSpec  `json:"project,omitempty"`

	Source string `json:"-"` // de dónde se cargó
}

// Binary devuelve la ruta del primer comando del cliente que esté en el PATH.
func (c Client) Binary() (string, bool) {
	for _, cmd := range c.Commands {
		if p, err := exec.LookPath(cmd); err == nil {
			return p, true
		}
	}
	return "", false
}

// BinaryFor devuelve la ruta del comando que se escribió, si es de este
// cliente (p. ej. `agent` o `cursor-agent`), o la del primero disponible.
func (c Client) BinaryFor(name string) (string, bool) {
	for _, cmd := range c.Commands {
		if cmd == name {
			if p, err := exec.LookPath(cmd); err == nil {
				return p, true
			}
		}
	}
	return c.Binary()
}

// Installed: algún comando está en el PATH o existe alguno de sus directorios.
func (c Client) Installed() bool {
	if _, ok := c.Binary(); ok {
		return true
	}
	for _, d := range c.Detect {
		if paths.Exists(paths.Expand(d)) {
			return true
		}
	}
	return false
}

// Interactive decide si una invocación con estos argumentos abre la interfaz
// interactiva (y por tanto se envuelve) o es un uso por script (se deja pasar).
func (c Client) Interactive(args []string) bool {
	for _, a := range args {
		if a == "--" {
			break
		}
		name := a
		if i := strings.IndexByte(a, '='); i > 0 && strings.HasPrefix(a, "-") {
			name = a[:i]
		}
		for _, f := range c.Passthrough.Flags {
			if name == f {
				return false
			}
		}
	}
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		for _, s := range c.Passthrough.Subcommands {
			if args[0] == s {
				return false
			}
		}
	}
	return true
}

func (c *Client) validate() error {
	if c.ID == "" {
		return fmt.Errorf("falta \"id\"")
	}
	if c.Name == "" {
		c.Name = c.ID
	}
	switch c.Delivery {
	case "":
		c.Delivery = "notify"
	case "hooks", "heuristic", "notify":
	default:
		return fmt.Errorf("delivery inválido %q", c.Delivery)
	}
	if c.MCP != nil {
		switch c.MCP.Format {
		case "json", "codex-toml":
			if c.MCP.Path == "" {
				return fmt.Errorf("mcp.path es obligatorio con format %q", c.MCP.Format)
			}
		case "command":
			if len(c.MCP.Add) == 0 || len(c.MCP.Remove) == 0 || c.MCP.Path == "" {
				return fmt.Errorf("mcp.add, mcp.remove y mcp.path son obligatorios con format \"command\"")
			}
		default:
			return fmt.Errorf("mcp.format desconocido %q (json, codex-toml, command)", c.MCP.Format)
		}
	}
	for _, h := range c.Hooks {
		switch h.Format {
		case "claude", "cursor", "antigravity", "codex-notify":
		default:
			return fmt.Errorf("hooks.format desconocido %q (claude, cursor, antigravity, codex-notify)", h.Format)
		}
		if h.Path == "" || len(h.Events) == 0 {
			return fmt.Errorf("hooks: se necesitan path y events")
		}
	}
	if p := c.Permissions; p != nil && (p.Path == "" || len(p.Allow) == 0) {
		return fmt.Errorf("permissions: se necesitan path y allow")
	}
	for i, r := range c.Rules {
		if r.Format == "" {
			c.Rules[i].Format = "markdown"
		}
		if c.Rules[i].Format != "markdown" || r.Path == "" {
			return fmt.Errorf("rules: se necesita path y format \"markdown\"")
		}
	}
	for _, a := range c.Agents {
		if a.Format != "markdown" && a.Format != "antigravity" {
			return fmt.Errorf("agents.format desconocido %q (markdown, antigravity)", a.Format)
		}
	}
	if p := c.Project; p != nil {
		dirs := append(append([]string{}, p.Skills...), p.Slash...)
		for _, a := range p.Agents {
			if a.Format != "markdown" && a.Format != "antigravity" && a.Format != "antigravity-md" {
				return fmt.Errorf("project.agents.format desconocido %q (markdown, antigravity, antigravity-md)", a.Format)
			}
			dirs = append(dirs, a.Dir)
		}
		for i, r := range p.Rules {
			if r.Format == "" {
				p.Rules[i].Format = "markdown"
			}
			switch f := p.Rules[i].Format; f {
			case "markdown", "claude", "cursor", "antigravity":
			default:
				return fmt.Errorf("project.rules.format desconocido %q (markdown, claude, cursor, antigravity)", f)
			}
			dirs = append(dirs, r.Dir)
		}
		for _, d := range dirs {
			if d == "" || filepath.IsAbs(d) || filepath.VolumeName(d) != "" || strings.HasPrefix(d, "/") || strings.HasPrefix(d, `\`) ||
				strings.HasPrefix(d, "~") || strings.HasPrefix(d, "{") || strings.Contains(d, "..") {
				return fmt.Errorf("project: %q debe ser una ruta relativa a la raíz del proyecto, sin \"..\"", d)
			}
		}
	}
	return nil
}

func parse(data []byte, source string) (Client, error) {
	var c Client
	if err := json.Unmarshal(data, &c); err != nil {
		return c, fmt.Errorf("%s: %w", source, err)
	}
	if err := c.validate(); err != nil {
		return c, fmt.Errorf("%s: %w", source, err)
	}
	c.Source = source
	return c, nil
}

// Dirs devuelve los directorios donde se buscan definiciones adicionales.
func Dirs() []string {
	return []string{filepath.Join(paths.Library(), "clients"), filepath.Join(paths.Home(), "clients")}
}

// Load devuelve todos los clientes (incluidos + biblioteca + personales) y los
// errores de los archivos inválidos, que se ignoran.
func Load() ([]Client, []error) {
	byID := map[string]Client{}
	var errs []error
	entries, _ := builtin.ReadDir("builtin")
	for _, e := range entries {
		data, _ := builtin.ReadFile("builtin/" + e.Name())
		c, err := parse(data, "incluido")
		if err != nil {
			errs = append(errs, err)
			continue
		}
		byID[c.ID] = c
	}
	for _, dir := range Dirs() { // los personales, al ir después, tienen prioridad
		files, _ := filepath.Glob(filepath.Join(dir, "*.json"))
		sort.Strings(files)
		for _, f := range files {
			data, err := os.ReadFile(f)
			if err != nil {
				errs = append(errs, err)
				continue
			}
			c, err := parse(data, f)
			if err != nil {
				errs = append(errs, err)
				continue
			}
			byID[c.ID] = c
		}
	}
	out := make([]Client, 0, len(byID))
	for _, c := range byID {
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, errs
}

// Get busca un cliente por id o por cualquiera de sus comandos.
func Get(name string) (Client, bool) {
	all, _ := Load()
	for _, c := range all {
		if c.ID == name {
			return c, true
		}
	}
	for _, c := range all {
		for _, cmd := range c.Commands {
			if cmd == name {
				return c, true
			}
		}
	}
	return Client{}, false
}
