// Package cfgfile edita archivos de configuración de los clientes (JSON y TOML)
// tocando solo lo que agentbus gestiona y guardando una copia del original la
// primera vez (<archivo>.agentbus.bak).
package cfgfile

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"agentbus/internal/paths"
)

// ReadJSONMap lee un objeto JSON; un archivo inexistente o vacío es un objeto vacío.
func ReadJSONMap(path string) (map[string]any, error) {
	m := map[string]any{}
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return m, nil
	}
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(string(data)) == "" {
		return m, nil
	}
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, fmt.Errorf("%s no es JSON válido: %w", path, err)
	}
	return m, nil
}

// WriteAtomic escribe el archivo de forma atómica (temporal + renombrar), para
// que un cliente nunca lea una configuración a medias aunque agentbus se
// interrumpa. Conserva los permisos y, si es un enlace simbólico (p. ej. a un
// repo de dotfiles), escribe en el archivo enlazado. No escribe si el
// contenido no cambia.
func WriteAtomic(path string, data []byte, mode os.FileMode) error {
	if r, err := filepath.EvalSymlinks(path); err == nil {
		path = r
	}
	if old, err := os.ReadFile(path); err == nil && string(old) == string(data) {
		return nil
	}
	if st, err := os.Stat(path); err == nil {
		mode = st.Mode().Perm()
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".agentbus-*")
	if err != nil {
		return os.WriteFile(path, data, mode)
	}
	_, werr := tmp.Write(data)
	cerr := tmp.Close()
	if werr == nil && cerr == nil {
		_ = os.Chmod(tmp.Name(), mode)
		if err := os.Rename(tmp.Name(), path); err == nil {
			return nil
		}
	}
	_ = os.Remove(tmp.Name())
	// p. ej. Windows con el archivo abierto por otro programa: escritura directa.
	return os.WriteFile(path, data, mode)
}

// BackupOnce copia el archivo a <archivo>.agentbus.bak si aún no hay copia.
func BackupOnce(path string) {
	bak := path + ".agentbus.bak"
	if paths.Exists(bak) {
		return
	}
	if data, err := os.ReadFile(path); err == nil {
		_ = os.WriteFile(bak, data, 0o600)
	}
}

// WriteJSONMap escribe el objeto conservando los permisos del archivo.
func WriteJSONMap(path string, m map[string]any) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	BackupOnce(path)
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	return WriteAtomic(path, append(data, '\n'), 0o644)
}

// Child devuelve m[key] como objeto, creándolo si no existe.
func Child(m map[string]any, key string) map[string]any {
	if c, ok := m[key].(map[string]any); ok {
		return c
	}
	c := map[string]any{}
	m[key] = c
	return c
}

// FileHas indica si el archivo existe y contiene needle.
func FileHas(path, needle string) bool {
	data, err := os.ReadFile(path)
	return err == nil && strings.Contains(string(data), needle)
}

// ---------- TOML (Codex), por texto para conservar comentarios ----------

// TOMLString devuelve s como cadena básica TOML (las cadenas JSON lo son).
func TOMLString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

// FirstTable encuentra la primera cabecera de tabla de un TOML.
var FirstTable = regexp.MustCompile(`(?m)^\s*\[`)

func blockRe(name string) *regexp.Regexp {
	begin, end := "# >>> agentbus "+name+"\n", "# <<< agentbus "+name+"\n"
	return regexp.MustCompile(`(?s)` + regexp.QuoteMeta(begin) + `(.*?)` + regexp.QuoteMeta(end) + `\n?`)
}

// TOMLBlock devuelve el contenido de un bloque marcado (y si existe).
func TOMLBlock(path, name string) (string, bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", false
	}
	m := blockRe(name).FindStringSubmatch(string(data))
	if m == nil {
		return "", false
	}
	return m[1], true
}

// StripTOMLBlocks quita del texto todos los bloques de agentbus.
func StripTOMLBlocks(text string) string {
	return regexp.MustCompile(`(?s)# >>> agentbus ([^\n]*)\n.*?# <<< agentbus ([^\n]*)\n\n?`).ReplaceAllString(text, "")
}

// SetTOMLBlock pone (o quita, si block == "") un bloque marcado. El bloque
// "notify" va antes de la primera tabla porque es una clave de nivel superior.
func SetTOMLBlock(path, name, block string) (bool, error) {
	data, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return false, err
	}
	text := string(data)
	begin, end := "# >>> agentbus "+name+"\n", "# <<< agentbus "+name+"\n"
	re := blockRe(name)
	stripped := text
	if block != "" && re.MatchString(text) {
		// Reemplazar en su sitio, para que el orden de los bloques no cambie.
		full := begin + block + end
		out := re.ReplaceAllStringFunc(text, func(m string) string {
			if strings.HasSuffix(m, end+"\n") {
				return full + "\n"
			}
			return full
		})
		if out == text {
			return false, nil
		}
		BackupOnce(path)
		return true, WriteAtomic(path, []byte(out), 0o600)
	}
	if re.MatchString(text) {
		stripped = strings.TrimRight(re.ReplaceAllString(text, ""), "\n")
		if stripped != "" {
			stripped += "\n"
		}
	}
	out := stripped
	if block != "" {
		full := begin + block + end
		if name == "notify" {
			out = full + stripped
		} else {
			if out != "" && !strings.HasSuffix(out, "\n") {
				out += "\n"
			}
			if out != "" {
				out += "\n"
			}
			out += full
		}
	}
	if out == text {
		return false, nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return false, err
	}
	BackupOnce(path)
	return true, WriteAtomic(path, []byte(out), 0o600)
}
