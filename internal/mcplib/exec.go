package mcplib

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"agentbus/internal/paths"
)

// extraDirs son lugares habituales de node, npx, uvx... que las apps gráficas
// (sobre todo en macOS) o los gestores de versiones dejan fuera del PATH.
func extraDirs() []string {
	h, _ := os.UserHomeDir()
	if runtime.GOOS == "windows" {
		return []string{
			filepath.Join(os.Getenv("ProgramFiles"), "nodejs"),
			filepath.Join(os.Getenv("APPDATA"), "npm"),
			filepath.Join(os.Getenv("LOCALAPPDATA"), "Volta", "bin"),
			filepath.Join(os.Getenv("APPDATA"), "fnm", "aliases", "default"),
			filepath.Join(h, ".local", "bin"),
		}
	}
	return []string{
		"/opt/homebrew/bin",
		"/usr/local/bin",
		filepath.Join(h, ".local", "bin"),
		filepath.Join(h, ".volta", "bin"),
		filepath.Join(h, ".bun", "bin"),
		filepath.Join(h, ".local", "share", "fnm", "aliases", "default", "bin"),
		filepath.Join(h, "Library", "Application Support", "fnm", "aliases", "default", "bin"),
		filepath.Join(h, ".fnm", "aliases", "default", "bin"),
		filepath.Join(h, ".cargo", "bin"),
	}
}

// LookCommand busca un programa en el PATH y, si no está, en los lugares
// habituales. dir es la carpeta que hay que añadir al PATH (vacía si ya estaba).
func LookCommand(name string) (path, dir string, err error) {
	if p, err := exec.LookPath(name); err == nil {
		return p, "", nil
	}
	if strings.ContainsAny(name, `/\`) {
		return "", "", fmt.Errorf("no existe %s", name)
	}
	exts := []string{""}
	if runtime.GOOS == "windows" {
		exts = []string{".exe", ".cmd", ".bat", ""}
	}
	for _, d := range extraDirs() {
		for _, e := range exts {
			p := filepath.Join(d, name+e)
			if st, err := os.Stat(p); err == nil && !st.IsDir() {
				return p, d, nil
			}
		}
	}
	return "", "", fmt.Errorf("no encuentro %q en el PATH", name)
}

// Exec lanza el servidor de la biblioteca con ese nombre, con las variables y
// secretos resueltos, conectado a la entrada y salida estándar del cliente.
// No escribe nada en la salida estándar: es el canal del protocolo MCP.
func Exec(name string) error {
	d, err := Get(name)
	if err != nil {
		return err
	}
	if d.URL != "" {
		return fmt.Errorf("%s es un servidor remoto (%s): el cliente se conecta directamente", name, d.URL)
	}
	if d.Disabled {
		return fmt.Errorf("%s está desactivado en %s", name, d.File)
	}
	srv, err := d.Resolve()
	if err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	path, dir, err := LookCommand(srv.Command)
	if err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	env := os.Environ()
	if dir != "" { // p. ej. npx necesita encontrar node a su lado
		env = setEnv(env, "PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	}
	for k, v := range srv.Env {
		env = setEnv(env, k, v)
	}
	env = setEnv(env, "AGENTBUS_LIBRARY", paths.Library())
	return execProcess(path, srv.Args, env)
}

func setEnv(env []string, key, value string) []string {
	out := env[:0:0]
	for _, kv := range env {
		k, _, _ := strings.Cut(kv, "=")
		if k == key || (runtime.GOOS == "windows" && strings.EqualFold(k, key)) {
			continue
		}
		out = append(out, kv)
	}
	return append(out, key+"="+value)
}
