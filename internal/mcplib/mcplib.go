// Package mcplib gestiona los servidores MCP de la biblioteca: cada uno se
// define una sola vez en <biblioteca>/mcp/<nombre>.json, en formato neutro, y
// agentbus lo registra en todos los clientes instalados.
//
// Los servidores locales (command) se registran como `agentbus mcp-exec
// <nombre>`: al arrancar, agentbus lee la definición, resuelve ${env:X} y
// ${secret:X} y lanza el servidor real. Así los tokens no quedan escritos en
// la configuración de ningún cliente y un cambio de versión en la biblioteca
// llega a todos sin tocar nada más. Los remotos (url) se registran tal cual,
// y cada cliente hace su propio inicio de sesión (OAuth).
package mcplib

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"agentbus/internal/cfgfile"
	"agentbus/internal/clients"
	"agentbus/internal/mcpcfg"
	"agentbus/internal/paths"
	"agentbus/internal/secrets"
)

// Def es la definición neutra de un servidor MCP.
type Def struct {
	Description string            `json:"description,omitempty"`
	Command     string            `json:"command,omitempty"`
	Args        []string          `json:"args,omitempty"`
	Env         map[string]string `json:"env,omitempty"`
	URL         string            `json:"url,omitempty"`
	Headers     map[string]string `json:"headers,omitempty"`
	Clients     []string          `json:"clients,omitempty"`  // solo estos clientes (vacío = todos)
	Requires    []string          `json:"requires,omitempty"` // programas necesarios (los revisa doctor)
	Disabled    bool              `json:"disabled,omitempty"`

	Name string `json:"-"`
	File string `json:"-"`
}

// Dir es la carpeta de definiciones dentro de la biblioteca.
func Dir() string { return filepath.Join(paths.Library(), "mcp") }

var (
	placeholder    = regexp.MustCompile(`\$\{(env|secret):([A-Za-z_][A-Za-z0-9_.-]*)(?:\|([^}]*))?\}`)
	anyPlaceholder = regexp.MustCompile(`\$\{[^}]*\}`)
)

func (d *Def) strings() []string {
	out := append([]string{d.Command}, d.Args...)
	for _, v := range d.Env {
		out = append(out, v)
	}
	return out
}

func (d *Def) validate() error {
	if !mcpcfg.NameRe.MatchString(d.Name) {
		return fmt.Errorf("nombre inválido %q: usa letras, números, - y _", d.Name)
	}
	if d.Name == "agentbus" {
		return fmt.Errorf("el nombre \"agentbus\" está reservado")
	}
	if (d.Command == "") == (d.URL == "") {
		return fmt.Errorf("indica \"command\" (servidor local) o \"url\" (remoto), no ambos")
	}
	if d.URL != "" {
		for _, v := range append([]string{d.URL}, mapValues(d.Headers)...) {
			if anyPlaceholder.MatchString(v) {
				return fmt.Errorf("los servidores remotos no admiten ${...}: quedaría escrito en la configuración de cada cliente. " +
					"Si necesita un token, defínelo como local con un puente: \"command\": \"npx\", \"args\": [\"-y\", \"mcp-remote\", \"<url>\", \"--header\", \"Authorization: Bearer ${secret:X}\"]")
			}
		}
		return nil
	}
	for _, s := range d.strings() {
		for _, m := range anyPlaceholder.FindAllString(s, -1) {
			if !placeholder.MatchString(m) {
				return fmt.Errorf("marcador desconocido %s (usa ${env:NOMBRE}, ${env:NOMBRE|por defecto} o ${secret:NOMBRE})", m)
			}
		}
	}
	return nil
}

func mapValues(m map[string]string) []string {
	var out []string
	for _, v := range m {
		out = append(out, v)
	}
	return out
}

// For indica si la definición se aplica al cliente.
func (d Def) For(clientID string) bool {
	if d.Disabled {
		return false
	}
	if len(d.Clients) == 0 {
		return true
	}
	for _, c := range d.Clients {
		if c == clientID {
			return true
		}
	}
	return false
}

// Entry es lo que se escribe en la configuración de los clientes.
func (d Def) Entry(bin string) mcpcfg.Server {
	if d.URL != "" {
		return mcpcfg.Server{URL: d.URL, Headers: d.Headers}
	}
	return mcpcfg.Server{Command: bin, Args: []string{"mcp-exec", d.Name}}
}

// Refs devuelve las variables de entorno y los secretos que usa la definición.
// Las variables con valor por defecto no se incluyen.
func (d Def) Refs() (envs, secretNames []string) {
	seen := map[string]bool{}
	for _, s := range d.strings() {
		for _, m := range placeholder.FindAllStringSubmatch(s, -1) {
			k := m[1] + ":" + m[2]
			if seen[k] || (m[1] == "env" && strings.Contains(m[0], "|")) {
				continue
			}
			seen[k] = true
			if m[1] == "env" {
				envs = append(envs, m[2])
			} else {
				secretNames = append(secretNames, m[2])
			}
		}
	}
	sort.Strings(envs)
	sort.Strings(secretNames)
	return
}

func expand(s string) (string, error) {
	var firstErr error
	out := placeholder.ReplaceAllStringFunc(s, func(m string) string {
		p := placeholder.FindStringSubmatch(m)
		switch p[1] {
		case "env":
			if v, ok := os.LookupEnv(p[2]); ok && v != "" {
				return v
			}
			if strings.Contains(m, "|") {
				return p[3]
			}
			if firstErr == nil {
				firstErr = fmt.Errorf("falta la variable de entorno %s", p[2])
			}
		case "secret":
			v, err := secrets.Get(p[2])
			if err == nil {
				return v
			}
			if firstErr == nil {
				firstErr = fmt.Errorf("falta el secreto %s: guárdalo una vez con `agentbus secrets set %s`", p[2], p[2])
			}
		}
		return ""
	})
	return out, firstErr
}

// Resolve sustituye ${env:...} y ${secret:...} para lanzar el servidor.
func (d Def) Resolve() (mcpcfg.Server, error) {
	var srv mcpcfg.Server
	var err error
	if srv.Command, err = expand(d.Command); err != nil {
		return srv, err
	}
	for _, a := range d.Args {
		v, err := expand(a)
		if err != nil {
			return srv, err
		}
		srv.Args = append(srv.Args, v)
	}
	if len(d.Env) > 0 {
		srv.Env = map[string]string{}
		for k, v := range d.Env {
			if srv.Env[k], err = expand(v); err != nil {
				return srv, err
			}
		}
	}
	return srv, nil
}

func parse(path string) (Def, error) {
	var d Def
	d.Name = strings.TrimSuffix(filepath.Base(path), ".json")
	d.File = path
	data, err := os.ReadFile(path)
	if err != nil {
		return d, err
	}
	if err := json.Unmarshal(data, &d); err != nil {
		return d, fmt.Errorf("mcp/%s.json: %w", d.Name, err)
	}
	if err := d.validate(); err != nil {
		return d, fmt.Errorf("mcp/%s.json: %w", d.Name, err)
	}
	return d, nil
}

// Load lee todas las definiciones. broken son los nombres de los archivos
// inválidos: sus entradas en los clientes no se tocan hasta que se corrijan.
func Load() (defs []Def, broken map[string]bool, errs []error) {
	broken = map[string]bool{}
	files, _ := filepath.Glob(filepath.Join(Dir(), "*.json"))
	sort.Strings(files)
	for _, f := range files {
		if strings.HasPrefix(filepath.Base(f), ".") {
			continue
		}
		d, err := parse(f)
		if err != nil {
			broken[d.Name] = true
			errs = append(errs, err)
			continue
		}
		defs = append(defs, d)
	}
	return
}

// Get lee una definición por nombre.
func Get(name string) (Def, error) {
	if !mcpcfg.NameRe.MatchString(name) {
		return Def{}, fmt.Errorf("nombre inválido %q", name)
	}
	path := filepath.Join(Dir(), name+".json")
	if !paths.Exists(path) {
		return Def{}, fmt.Errorf("no existe el servidor MCP %q en %s", name, Dir())
	}
	return parse(path)
}

// ---------- registro en los clientes ----------

// Managed es una entrada que agentbus escribió en un cliente.
type Managed struct {
	Target string        `json:"target"`
	Client string        `json:"client"`
	Name   string        `json:"name"`
	Entry  mcpcfg.Server `json:"entry"`
}

func (m Managed) key() string { return m.Target + "\x00" + m.Name }

func manifestPath() string { return filepath.Join(paths.Home(), "mcp-servers.json") }

// Status devuelve las entradas gestionadas.
func Status() []Managed {
	var ms []Managed
	if data, err := os.ReadFile(manifestPath()); err == nil {
		_ = json.Unmarshal(data, &ms)
	}
	return ms
}

func saveManifest(ms []Managed) error {
	sort.Slice(ms, func(i, j int) bool { return ms[i].key() < ms[j].key() })
	data, _ := json.MarshalIndent(ms, "", "  ")
	if err := os.MkdirAll(paths.Home(), 0o700); err != nil {
		return err
	}
	return cfgfile.WriteAtomic(manifestPath(), append(data, '\n'), 0o600)
}

type Change struct {
	Client string
	Name   string
	Where  string
	File   string // definición en la biblioteca
}

type Report struct {
	Added, Updated, Removed []Change
	Conflicts               []string
	Errors                  []error
}

// Sync registra las definiciones en todos los clientes instalados, actualiza
// las que cambiaron y quita las que ya no están. Nunca reemplaza un servidor
// del mismo nombre configurado a mano (lo reporta como conflicto) ni borra una
// entrada que alguien modificó después.
func Sync(cls []clients.Client, bin string) Report {
	var r Report
	defs, broken, errs := Load()
	r.Errors = append(r.Errors, errs...)
	old := Status()
	managed := map[string]Managed{}
	for _, m := range old {
		managed[m.key()] = m
	}
	seen := map[string]bool{}
	byTarget := map[string]clients.Client{}
	var next []Managed

	for _, c := range cls {
		if c.MCP == nil || !c.Installed() {
			continue
		}
		t := mcpcfg.Target(c.MCP, c.ID)
		if _, dup := byTarget[t]; dup {
			continue // otro cliente comparte esta configuración
		}
		byTarget[t] = c
		for _, d := range defs {
			if !d.For(c.ID) {
				continue
			}
			want := d.Entry(bin)
			k := t + "\x00" + d.Name
			seen[k] = true
			prev, ours := managed[k]
			cur, found, err := mcpcfg.Get(c.MCP, d.Name)
			if err != nil {
				r.Errors = append(r.Errors, fmt.Errorf("%s: %w", c.ID, err))
				if ours {
					next = append(next, prev)
				}
				continue
			}
			if found && !ours && !cur.Equal(want) {
				r.Conflicts = append(r.Conflicts, fmt.Sprintf("%s: ya hay un MCP %q configurado a mano en %s; bórralo (o renómbralo) para que agentbus registre el de la biblioteca",
					c.ID, d.Name, mcpcfg.Where(c.MCP)))
				continue
			}
			changed, err := mcpcfg.Put(c.MCP, d.Name, want)
			if err != nil {
				r.Errors = append(r.Errors, fmt.Errorf("%s: MCP %s: %w", c.ID, d.Name, err))
				if ours {
					next = append(next, prev)
				}
				continue
			}
			next = append(next, Managed{Target: t, Client: c.ID, Name: d.Name, Entry: want})
			ch := Change{Client: c.ID, Name: d.Name, Where: mcpcfg.Where(c.MCP), File: d.File}
			switch {
			case changed && found:
				r.Updated = append(r.Updated, ch)
			case changed:
				r.Added = append(r.Added, ch)
			}
		}
	}

	for _, m := range old {
		if seen[m.key()] {
			continue
		}
		c, ok := byTarget[m.Target]
		if !ok || broken[m.Name] { // cliente no instalado ahora, o definición con errores: no tocar
			next = append(next, m)
			continue
		}
		cur, found, err := mcpcfg.Get(c.MCP, m.Name)
		if err != nil {
			r.Errors = append(r.Errors, fmt.Errorf("%s: %w", c.ID, err))
			next = append(next, m)
			continue
		}
		if !found {
			continue
		}
		if !cur.Equal(m.Entry) {
			r.Conflicts = append(r.Conflicts, fmt.Sprintf("%s: el MCP %q ya no está en la biblioteca, pero se modificó a mano: lo dejo", c.ID, m.Name))
			continue
		}
		if _, err := mcpcfg.Delete(c.MCP, m.Name); err != nil {
			r.Errors = append(r.Errors, fmt.Errorf("%s: MCP %s: %w", c.ID, m.Name, err))
			next = append(next, m)
			continue
		}
		r.Removed = append(r.Removed, Change{Client: c.ID, Name: m.Name, Where: mcpcfg.Where(c.MCP)})
	}
	if err := saveManifest(next); err != nil {
		r.Errors = append(r.Errors, err)
	}
	return r
}

// RemoveAll quita de los clientes todos los servidores de la biblioteca (al
// desinstalar). Los que alguien modificó a mano se dejan.
func RemoveAll(cls []clients.Client) Report {
	var r Report
	byID := map[string]clients.Client{}
	for _, c := range cls {
		byID[c.ID] = c
	}
	var keep []Managed
	for _, m := range Status() {
		c, ok := byID[m.Client]
		if !ok || c.MCP == nil {
			continue
		}
		cur, found, err := mcpcfg.Get(c.MCP, m.Name)
		if err != nil || !found || !cur.Equal(m.Entry) {
			continue
		}
		if _, err := mcpcfg.Delete(c.MCP, m.Name); err != nil {
			r.Errors = append(r.Errors, fmt.Errorf("%s: MCP %s: %w", c.ID, m.Name, err))
			keep = append(keep, m)
			continue
		}
		r.Removed = append(r.Removed, Change{Client: c.ID, Name: m.Name, Where: mcpcfg.Where(c.MCP)})
	}
	if err := saveManifest(keep); err != nil {
		r.Errors = append(r.Errors, err)
	}
	return r
}
