// Package secrets guarda valores personales (tokens, claves de API) que usan
// los servidores MCP de la biblioteca, para que nunca estén en texto plano en
// la configuración de los clientes ni en el repositorio del equipo.
//
// Se guardan en el almacén del sistema: Llavero (macOS), Administrador de
// credenciales (Windows) o Secret Service (Linux: GNOME Keyring, KWallet). Si
// no hay almacén disponible (servidores sin escritorio, WSL), se usa
// ~/.agentbus/secrets.json con permisos 0600. AGENTBUS_SECRETS=file fuerza
// el archivo.
package secrets

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"

	"github.com/zalando/go-keyring"

	"agentbus/internal/paths"
)

const service = "agentbus"

// ErrNotFound: el secreto no está guardado.
var ErrNotFound = errors.New("secreto no guardado")

var nameRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.-]*$`)

// ValidName indica si el nombre es válido (letras, números, _ . -).
func ValidName(name string) bool { return nameRe.MatchString(name) }

type Entry struct {
	Name    string `json:"name"`
	Backend string `json:"backend"` // keyring | file
}

func indexPath() string { return filepath.Join(paths.Home(), "secrets-index.json") }
func filePath() string  { return filepath.Join(paths.Home(), "secrets.json") }

func fileOnly() bool { return os.Getenv("AGENTBUS_SECRETS") == "file" }

func readMap(path string) map[string]string {
	m := map[string]string{}
	if data, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(data, &m)
	}
	return m
}

func writeMap(path string, m map[string]string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	data, _ := json.MarshalIndent(m, "", "  ")
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(data, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// Set guarda el secreto. Devuelve dónde quedó: "keyring" o "file".
func Set(name, value string) (string, error) {
	if !ValidName(name) {
		return "", fmt.Errorf("nombre de secreto inválido %q (letras, números, _ . -)", name)
	}
	backend := "file"
	if !fileOnly() {
		if err := keyring.Set(service, name, value); err == nil {
			backend = "keyring"
		}
	}
	files := readMap(filePath())
	if backend == "file" {
		files[name] = value
	} else {
		delete(files, name)
	}
	if err := writeMap(filePath(), files); err != nil {
		return "", err
	}
	idx := readMap(indexPath())
	idx[name] = backend
	return backend, writeMap(indexPath(), idx)
}

// Get lee el secreto.
func Get(name string) (string, error) {
	if readMap(indexPath())[name] != "file" && !fileOnly() {
		if v, err := keyring.Get(service, name); err == nil {
			return v, nil
		}
	}
	if v, ok := readMap(filePath())[name]; ok {
		return v, nil
	}
	return "", ErrNotFound
}

// Has indica si el secreto está guardado.
func Has(name string) bool {
	_, err := Get(name)
	return err == nil
}

// Delete borra el secreto de donde esté.
func Delete(name string) error {
	if !fileOnly() {
		if err := keyring.Delete(service, name); err != nil && !errors.Is(err, keyring.ErrNotFound) && readMap(indexPath())[name] == "keyring" {
			return err
		}
	}
	files := readMap(filePath())
	if _, ok := files[name]; ok {
		delete(files, name)
		if err := writeMap(filePath(), files); err != nil {
			return err
		}
	}
	idx := readMap(indexPath())
	delete(idx, name)
	return writeMap(indexPath(), idx)
}

// List devuelve los nombres guardados (nunca los valores).
func List() []Entry {
	var out []Entry
	for name, backend := range readMap(indexPath()) {
		out = append(out, Entry{Name: name, Backend: backend})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}
