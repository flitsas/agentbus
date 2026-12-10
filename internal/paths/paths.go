// Package paths centraliza las rutas de agentbus y la expansión de rutas de
// las definiciones de clientes ("~", "{env:VAR|valor por defecto}").
package paths

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
)

// Home es el directorio de agentbus: $AGENTBUS_HOME o ~/.agentbus.
func Home() string {
	if h := os.Getenv("AGENTBUS_HOME"); h != "" {
		return h
	}
	h, err := os.UserHomeDir()
	if err != nil {
		return ".agentbus"
	}
	return filepath.Join(h, ".agentbus")
}

// defaultLibrary se puede fijar al compilar para todo un equipo:
//
//	-ldflags "-X agentbus/internal/paths.defaultLibrary=~/.flitAi"
var defaultLibrary = ""

// DefaultLibrary es la ubicación de la biblioteca si no se configura otra.
func DefaultLibrary() string {
	if defaultLibrary != "" {
		return Expand(defaultLibrary)
	}
	return filepath.Join(Home(), "library")
}

// Library es la biblioteca compartida de skills, agentes y clientes. Orden:
//  1. $AGENTBUS_LIBRARY
//  2. "library" en ~/.agentbus/config.json: una ruta, o un objeto por sistema
//     operativo {"linux": "...", "darwin": "...", "windows": "...", "default": "..."}
//  3. ~/.agentbus/library
func Library() string {
	if v := os.Getenv("AGENTBUS_LIBRARY"); v != "" {
		return Expand(v)
	}
	if v := LibrarySetting(runtime.GOOS); v != "" {
		return Expand(v)
	}
	return DefaultLibrary()
}

// ConfigPath es el archivo de configuración de agentbus.
func ConfigPath() string { return filepath.Join(Home(), "config.json") }

func readConfig() map[string]any {
	m := map[string]any{}
	if data, err := os.ReadFile(ConfigPath()); err == nil {
		_ = json.Unmarshal(data, &m)
	}
	return m
}

// ConfigGet devuelve una clave de primer nivel de config.json (nil si no está).
func ConfigGet(key string) any { return readConfig()[key] }

// ConfigSet guarda una clave de primer nivel en config.json (nil la borra).
func ConfigSet(key string, value any) error {
	m := readConfig()
	if value == nil {
		delete(m, key)
	} else {
		m[key] = value
	}
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(Home(), 0o700); err != nil {
		return err
	}
	return os.WriteFile(ConfigPath(), append(data, '\n'), 0o600)
}

// HasOwnLibrarySetting indica si un sistema tiene una entrada propia (no "default").
func HasOwnLibrarySetting(goos string) bool {
	if v, ok := readConfig()["library"].(map[string]any); ok {
		s, _ := v[goos].(string)
		return s != ""
	}
	return false
}

// LibrarySetting devuelve la ruta configurada para un sistema (sin expandir).
func LibrarySetting(goos string) string {
	switch v := readConfig()["library"].(type) {
	case string:
		return v
	case map[string]any:
		if s, ok := v[goos].(string); ok && s != "" {
			return s
		}
		if s, ok := v["default"].(string); ok {
			return s
		}
	}
	return ""
}

// SetLibrarySetting guarda la ruta de la biblioteca para un sistema operativo
// ("linux", "darwin", "windows") o para todos ("default"). Una ruta vacía la quita.
func SetLibrarySetting(goos, value string) error {
	lib := map[string]any{}
	switch v := readConfig()["library"].(type) {
	case string:
		lib["default"] = v
	case map[string]any:
		lib = v
	}
	if value == "" {
		delete(lib, goos)
	} else {
		lib[goos] = value
	}
	if len(lib) == 0 {
		return ConfigSet("library", nil)
	}
	return ConfigSet("library", lib)
}

var envRe = regexp.MustCompile(`\{env:([A-Za-z_][A-Za-z0-9_]*)\|([^}]*)\}`)

// Expand resuelve "{env:VAR|defecto}" y "~" y normaliza separadores.
func Expand(p string) string {
	p = envRe.ReplaceAllStringFunc(p, func(m string) string {
		sub := envRe.FindStringSubmatch(m)
		if v := os.Getenv(sub[1]); v != "" {
			return v
		}
		return sub[2]
	})
	if p == "~" || strings.HasPrefix(p, "~/") {
		if h, err := os.UserHomeDir(); err == nil {
			p = filepath.Join(h, p[1:])
		}
	}
	return filepath.Clean(filepath.FromSlash(p))
}

// Exists indica si la ruta existe.
func Exists(p string) bool {
	_, err := os.Lstat(p)
	return err == nil
}

// Exe devuelve la ruta absoluta del binario de agentbus. Se usa en las
// configuraciones para no depender del PATH (las apps gráficas, sobre todo en
// macOS, no heredan el PATH del shell).
func Exe() string {
	p, err := os.Executable()
	if err != nil {
		return "agentbus"
	}
	if r, err := filepath.EvalSymlinks(p); err == nil {
		p = r
	}
	return p
}
