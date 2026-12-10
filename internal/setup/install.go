// Package setup instala agentbus de forma global (a nivel de usuario) en todos
// los clientes de IA detectados, según sus definiciones declarativas.
package setup

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"

	"agentbus/internal/cfgfile"
	"agentbus/internal/clients"
	"agentbus/internal/mcpcfg"
	"agentbus/internal/paths"
)

// Exe devuelve la ruta absoluta del binario de agentbus.
func Exe() string { return paths.Exe() }

// HookCmd construye la línea de comando de un hook.
func HookCmd(bin string, args ...string) string {
	b := bin
	if runtime.GOOS == "windows" {
		b = filepath.ToSlash(b) // los hooks de Claude en Windows corren en Git Bash
	}
	return quotedCmd(b, args)
}

// nativeHookCmd: la ruta tal cual, para clientes que no usan Git Bash en Windows.
func nativeHookCmd(bin string, args ...string) string { return quotedCmd(bin, args) }

func quotedCmd(b string, args []string) string {
	if strings.ContainsAny(b, " \t") {
		b = `"` + b + `"`
	}
	return strings.Join(append([]string{b}, args...), " ")
}

// antigravityKey: nombre del hook de agentbus en ~/.gemini/config/hooks.json.
func antigravityKey(c clients.Client) string { return "agentbus-" + c.ID }

func isOurCommand(s string) bool {
	return strings.Contains(s, "agentbus") && strings.Contains(s, " hook ")
}

// ---------- MCP ----------

var agentbusServer = func(bin string) mcpcfg.Server { return mcpcfg.Server{Command: bin, Args: []string{"mcp"}} }

func installMCP(c clients.Client, bin string) (string, error) {
	changed, err := mcpcfg.Put(c.MCP, "agentbus", agentbusServer(bin))
	if err != nil || !changed {
		return "MCP: sin cambios", err
	}
	return "MCP: registrado en " + mcpcfg.Where(c.MCP), nil
}

func uninstallMCP(c clients.Client) (string, error) {
	removed, err := mcpcfg.Delete(c.MCP, "agentbus")
	if err != nil || !removed {
		return "", err
	}
	return "MCP eliminado", nil
}

var tomlNotify = regexp.MustCompile(`(?m)^\s*notify\s*=`)

// ---------- hooks ----------

// installHooks instala todas las especificaciones de hooks del cliente.
func installHooks(c clients.Client, bin string) (string, []string, error) {
	var parts, warnings []string
	for _, h := range c.Hooks {
		res, w, err := installHook(c, h, bin)
		warnings = append(warnings, w...)
		if err != nil {
			return "", warnings, err
		}
		if res != "hooks: sin cambios" || len(parts) == 0 {
			parts = append(parts, res)
		}
	}
	if len(parts) > 1 && parts[0] == "hooks: sin cambios" {
		parts = parts[1:]
	}
	return strings.Join(parts, " · "), warnings, nil
}

func installHook(c clients.Client, h clients.HookSpec, bin string) (string, []string, error) {
	path := paths.Expand(h.Path)
	var warnings []string
	switch h.Format {
	case "claude", "cursor":
		m, err := cfgfile.ReadJSONMap(path)
		if err != nil {
			return "", nil, err
		}
		before, _ := json.Marshal(m)
		if h.Format == "cursor" {
			if _, ok := m["version"]; !ok {
				m["version"] = 1
			}
		}
		hooks := cfgfile.Child(m, "hooks")
		for ev := range h.Events {
			list := removeOurHooks(hooks[ev])
			cmd := HookCmd(bin, "hook", c.ID, ev)
			if h.Format == "claude" {
				list = append(list, map[string]any{"hooks": []any{map[string]any{"type": "command", "command": cmd, "timeout": 10}}})
			} else {
				list = append(list, map[string]any{"command": cmd})
			}
			hooks[ev] = list
		}
		addAllow(m, h.Allow)
		after, _ := json.Marshal(m)
		if string(before) == string(after) {
			return "hooks: sin cambios", nil, nil
		}
		return fmt.Sprintf("hooks: %d eventos en %s", len(h.Events), path), nil, cfgfile.WriteJSONMap(path, m)
	case "antigravity":
		// {"<nombre>": {"<Evento>": [{"type": "command", "command": ..., "timeout": N}]}}
		m, err := cfgfile.ReadJSONMap(path)
		if err != nil {
			return "", nil, err
		}
		before, _ := json.Marshal(m[antigravityKey(c)])
		entry := map[string]any{}
		for ev := range h.Events {
			entry[ev] = []any{map[string]any{"type": "command", "command": nativeHookCmd(bin, "hook", c.ID, ev), "timeout": 10}}
		}
		after, _ := json.Marshal(entry)
		if string(before) == string(after) {
			return "hooks: sin cambios", nil, nil
		}
		m[antigravityKey(c)] = entry
		return fmt.Sprintf("hooks: %d eventos en %s", len(h.Events), path), nil, cfgfile.WriteJSONMap(path, m)
	case "codex-notify":
		data, _ := os.ReadFile(path)
		top := string(data)
		if i := cfgfile.FirstTable.FindStringIndex(top); i != nil {
			top = top[:i[0]]
		}
		ours := regexp.MustCompile(`(?s)# >>> agentbus notify\n.*?# <<< agentbus notify\n`)
		if tomlNotify.MatchString(ours.ReplaceAllString(top, "")) {
			warnings = append(warnings, c.Name+" ya tiene un `notify` propio: no lo toco. Para entrega automática, haz que tu script llame también a `"+HookCmd(bin, "hook", c.ID)+" <json>`.")
			return "hooks: omitidos", warnings, nil
		}
		block := "notify = [" + cfgfile.TOMLString(bin) + ", \"hook\", \"" + c.ID + "\"]\n"
		changed, err := cfgfile.SetTOMLBlock(path, "notify", block)
		if err != nil {
			return "", warnings, err
		}
		if !changed {
			return "hooks: sin cambios", warnings, nil
		}
		return "hooks: notify en " + path, warnings, nil
	}
	return "", nil, nil
}

func removeOurHooks(v any) []any {
	list, _ := v.([]any)
	var out []any
	for _, item := range list {
		data, _ := json.Marshal(item)
		if isOurCommand(string(data)) {
			continue
		}
		out = append(out, item)
	}
	return out
}

func uninstallHooks(c clients.Client) (string, error) {
	var parts []string
	for _, h := range c.Hooks {
		res, err := uninstallHook(c, h)
		if err != nil {
			return "", err
		}
		if res != "" {
			parts = append(parts, res)
		}
	}
	return strings.Join(parts, " · "), nil
}

func uninstallHook(c clients.Client, h clients.HookSpec) (string, error) {
	path := paths.Expand(h.Path)
	if !paths.Exists(path) {
		return "", nil
	}
	switch h.Format {
	case "claude", "cursor":
		m, err := cfgfile.ReadJSONMap(path)
		if err != nil {
			return "", err
		}
		before, _ := json.Marshal(m)
		hooks := cfgfile.Child(m, "hooks")
		for ev := range hooks {
			list := removeOurHooks(hooks[ev])
			if len(list) == 0 {
				delete(hooks, ev)
			} else {
				hooks[ev] = list
			}
		}
		if len(hooks) == 0 {
			delete(m, "hooks")
		}
		removeAllow(m, h.Allow)
		after, _ := json.Marshal(m)
		if string(before) == string(after) {
			return "", nil
		}
		return "hooks eliminados", cfgfile.WriteJSONMap(path, m)
	case "antigravity":
		m, err := cfgfile.ReadJSONMap(path)
		if err != nil {
			return "", err
		}
		if _, ok := m[antigravityKey(c)]; !ok {
			return "", nil
		}
		delete(m, antigravityKey(c))
		return "hooks eliminados", cfgfile.WriteJSONMap(path, m)
	case "codex-notify":
		changed, err := cfgfile.SetTOMLBlock(path, "notify", "")
		if changed {
			return "notify eliminado", err
		}
		return "", err
	}
	return "", nil
}

// ---------- permisos ----------

// addAllow añade reglas a m["permissions"]["allow"] sin duplicarlas.
func addAllow(m map[string]any, rules []string) {
	if len(rules) == 0 {
		return
	}
	perms := cfgfile.Child(m, "permissions")
	allow, _ := perms["allow"].([]any)
	for _, a := range rules {
		found := false
		for _, x := range allow {
			if x == a {
				found = true
			}
		}
		if !found {
			allow = append(allow, a)
		}
	}
	perms["allow"] = allow
}

// removeAllow quita esas reglas y lo que quede vacío.
func removeAllow(m map[string]any, rules []string) {
	perms, ok := m["permissions"].(map[string]any)
	if !ok || len(rules) == 0 {
		return
	}
	allow, _ := perms["allow"].([]any)
	var keep []any
	for _, x := range allow {
		drop := false
		for _, a := range rules {
			if x == a {
				drop = true
			}
		}
		if !drop {
			keep = append(keep, x)
		}
	}
	perms["allow"] = keep
	if len(keep) == 0 {
		delete(perms, "allow")
	}
	if len(perms) == 0 {
		delete(m, "permissions")
	}
}

func installPermissions(c clients.Client) (string, error) {
	path := paths.Expand(c.Permissions.Path)
	m, err := cfgfile.ReadJSONMap(path)
	if err != nil {
		return "", err
	}
	before, _ := json.Marshal(m)
	addAllow(m, c.Permissions.Allow)
	if after, _ := json.Marshal(m); string(before) == string(after) {
		return "", nil
	}
	return "permisos: herramientas de agentbus permitidas", cfgfile.WriteJSONMap(path, m)
}

func uninstallPermissions(c clients.Client) (string, error) {
	path := paths.Expand(c.Permissions.Path)
	if !paths.Exists(path) {
		return "", nil
	}
	m, err := cfgfile.ReadJSONMap(path)
	if err != nil {
		return "", err
	}
	before, _ := json.Marshal(m)
	removeAllow(m, c.Permissions.Allow)
	if after, _ := json.Marshal(m); string(before) == string(after) {
		return "", nil
	}
	return "permisos eliminados", cfgfile.WriteJSONMap(path, m)
}

// ---------- instalación completa ----------

type Result struct {
	Lines    []string
	Warnings []string
}

func (r *Result) add(format string, a ...any) { r.Lines = append(r.Lines, fmt.Sprintf(format, a...)) }
func (r *Result) warn(format string, a ...any) {
	r.Warnings = append(r.Warnings, fmt.Sprintf(format, a...))
}

// Install configura MCP y hooks en cada cliente instalado (o en los pedidos).
func Install(all []clients.Client, only []string, bin string) Result {
	var r Result
	want := map[string]bool{}
	for _, id := range only {
		want[id] = true
	}
	done := map[string]bool{}
	for _, c := range all {
		if len(only) > 0 && !want[c.ID] {
			continue
		}
		if !c.Installed() {
			if want[c.ID] {
				r.warn("%s: no está instalado en esta máquina", c.Name)
			}
			continue
		}
		var parts []string
		if c.MCP != nil {
			res, err := installMCP(c, bin)
			if err != nil {
				r.warn("%s: %v", c.Name, err)
			} else {
				parts = append(parts, res)
			}
		}
		if len(c.Hooks) > 0 {
			res, w, err := installHooks(c, bin)
			r.Warnings = append(r.Warnings, w...)
			if err != nil {
				r.warn("%s: %v", c.Name, err)
			} else {
				parts = append(parts, res)
			}
		}
		if c.Permissions != nil {
			if res, err := installPermissions(c); err != nil {
				r.warn("%s: %v", c.Name, err)
			} else if res != "" {
				parts = append(parts, res)
			}
		}
		if len(parts) == 0 {
			parts = append(parts, "sin MCP ni hooks definidos")
		}
		done[c.ID] = true
		r.add("%-22s %s", c.Name, strings.Join(parts, " · "))
	}
	markSeen(all, done, bin)
	return r
}

// clients-seen.json recuerda, por cliente instalado, si agentbus lo
// configuró y con qué definición (huella de su MCP, hooks y binario). Así se
// configuran solos los clientes instalados después, y se vuelven a aplicar
// las definiciones que cambian (p. ej. una versión nueva de agentbus o un JSON
// del equipo), sin tocar los que alguien descartó con `install --clients`.
type seenEntry struct {
	Configured bool   `json:"configured"`
	Hash       string `json:"hash,omitempty"`
}

func seenPath() string { return filepath.Join(paths.Home(), "clients-seen.json") }

func loadSeen() map[string]seenEntry {
	m := map[string]seenEntry{}
	data, err := os.ReadFile(seenPath())
	if err != nil {
		return m
	}
	if json.Unmarshal(data, &m) != nil {
		var ids []string // formato anterior: lista de ids
		if json.Unmarshal(data, &ids) == nil {
			for _, id := range ids {
				m[id] = seenEntry{Configured: true}
			}
		}
	}
	return m
}

func defHash(c clients.Client, bin string) string {
	data, _ := json.Marshal(struct {
		MCP   *clients.MCPSpec
		Hooks clients.HookList
		Perms *clients.Permissions `json:",omitempty"`
		Bin   string
	}{c.MCP, c.Hooks, c.Permissions, bin})
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:8])
}

func markSeen(all []clients.Client, configured map[string]bool, bin string) {
	seen := loadSeen()
	for _, c := range all {
		if !c.Installed() {
			continue
		}
		if configured[c.ID] {
			seen[c.ID] = seenEntry{Configured: true, Hash: defHash(c, bin)}
		} else if _, ok := seen[c.ID]; !ok {
			seen[c.ID] = seenEntry{Configured: false}
		}
	}
	data, _ := json.MarshalIndent(seen, "", "  ")
	_ = os.MkdirAll(paths.Home(), 0o700)
	_ = cfgfile.WriteAtomic(seenPath(), data, 0o600)
}

// ConfigureNew configura los clientes instalados después de agentbus (MCP de
// agentbus y hooks) y vuelve a aplicar las definiciones que cambiaron. La
// llama AutoSync. Devuelve los nombres de los clientes nuevos.
func ConfigureNew(all []clients.Client) []string {
	seen := loadSeen()
	bin := Exe()
	var ids, names []string
	for _, c := range all {
		if !c.Installed() || (c.MCP == nil && len(c.Hooks) == 0) {
			continue
		}
		e, known := seen[c.ID]
		switch {
		case !known: // instalado después
			ids = append(ids, c.ID)
			names = append(names, c.Name)
		case e.Configured && e.Hash != defHash(c, bin): // definición cambiada
			ids = append(ids, c.ID)
		}
	}
	if len(ids) > 0 {
		Install(all, ids, bin)
	}
	return names
}

// Uninstall deshace Install en todos los clientes conocidos.
func Uninstall(all []clients.Client) Result {
	var r Result
	for _, c := range all {
		var parts []string
		if c.MCP != nil {
			if res, err := uninstallMCP(c); err != nil {
				r.warn("%s: %v", c.Name, err)
			} else if res != "" {
				parts = append(parts, res)
			}
		}
		if len(c.Hooks) > 0 {
			if res, err := uninstallHooks(c); err != nil {
				r.warn("%s: %v", c.Name, err)
			} else if res != "" {
				parts = append(parts, res)
			}
		}
		if c.Permissions != nil {
			if res, err := uninstallPermissions(c); err != nil {
				r.warn("%s: %v", c.Name, err)
			} else if res != "" {
				parts = append(parts, res)
			}
		}
		if len(parts) > 0 {
			r.add("%-22s %s", c.Name, strings.Join(parts, " · "))
		}
	}
	return r
}

// Configured indica si MCP y hooks del cliente están instalados (para doctor).
func Configured(c clients.Client) (mcp, hooks bool) {
	if c.MCP != nil {
		_, mcp, _ = mcpcfg.Get(c.MCP, "agentbus")
	}
	if len(c.Hooks) > 0 {
		hooks = true
		for _, h := range c.Hooks {
			path := paths.Expand(h.Path)
			if h.Format == "codex-notify" {
				hooks = hooks && cfgfile.FileHas(path, "# >>> agentbus notify")
			} else {
				hooks = hooks && cfgfile.FileHas(path, "agentbus") && cfgfile.FileHas(path, " hook "+c.ID)
			}
		}
	}
	return
}
