package setup

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"agentbus/internal/paths"
)

// Los releases publican binarios sueltos: agentbus_<os>_<arch>[.exe] y checksums.txt.
func assetName() string {
	name := fmt.Sprintf("agentbus_%s_%s", runtime.GOOS, runtime.GOARCH)
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	return name
}

// GitHubCLI devuelve la ruta del GitHub CLI de verdad (ver paths.GitHubCLI).
func GitHubCLI() string { return paths.GitHubCLI() }

// latestTag devuelve la etiqueta del último release, sin descargar nada: la
// comprobación periódica es así barata y solo se descarga cuando hay una
// versión nueva. Usa `gh` si está (repos privados) y si no, la API pública.
func latestTag(repo string) (string, error) {
	if gh := GitHubCLI(); gh != "" {
		cmd := exec.Command(gh, "release", "view", "--repo", repo, "--json", "tagName", "--jq", ".tagName")
		cmd.Env = append(os.Environ(), "GH_PROMPT_DISABLED=1", "GH_NO_UPDATE_NOTIFIER=1")
		if out, err := cmd.Output(); err == nil {
			if tag := strings.TrimSpace(string(out)); tag != "" {
				return tag, nil
			}
		}
	}
	client := &http.Client{Timeout: 30 * time.Second}
	resp, err := client.Get("https://api.github.com/repos/" + repo + "/releases/latest")
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return "", fmt.Errorf("GitHub respondió %s (si el repo es privado, instala y autentica `gh`)", resp.Status)
	}
	var rel struct {
		Tag string `json:"tag_name"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&rel); err != nil {
		return "", err
	}
	if rel.Tag == "" {
		return "", fmt.Errorf("no hay releases en %s", repo)
	}
	return rel.Tag, nil
}

// download obtiene los archivos del último release. Usa `gh` si está
// disponible (sirve para repos privados con la sesión de GitHub de cada
// persona) y si no, la API pública de GitHub.
func download(repo, dir string, files ...string) (string, error) {
	if gh := GitHubCLI(); gh != "" {
		args := []string{"release", "download", "--repo", repo, "--dir", dir, "--clobber"}
		for _, f := range files {
			args = append(args, "--pattern", f)
		}
		out, err := exec.Command(gh, args...).CombinedOutput()
		if err == nil {
			tag, _ := exec.Command(gh, "release", "view", "--repo", repo, "--json", "tagName", "--jq", ".tagName").Output()
			return strings.TrimSpace(string(tag)), nil
		}
		if !strings.Contains(string(out), "not found") {
			return "", fmt.Errorf("gh release download: %s", strings.TrimSpace(string(out)))
		}
	}
	client := &http.Client{Timeout: 2 * time.Minute}
	resp, err := client.Get("https://api.github.com/repos/" + repo + "/releases/latest")
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return "", fmt.Errorf("GitHub respondió %s (si el repo es privado, instala y autentica `gh`)", resp.Status)
	}
	var rel struct {
		Tag    string `json:"tag_name"`
		Assets []struct {
			Name string `json:"name"`
			URL  string `json:"browser_download_url"`
		} `json:"assets"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&rel); err != nil {
		return "", err
	}
	for _, f := range files {
		url := ""
		for _, a := range rel.Assets {
			if a.Name == f {
				url = a.URL
			}
		}
		if url == "" {
			return "", fmt.Errorf("el release %s no tiene %s", rel.Tag, f)
		}
		r, err := client.Get(url)
		if err != nil {
			return "", err
		}
		out, err := os.Create(filepath.Join(dir, f))
		if err == nil {
			_, err = io.Copy(out, r.Body)
			out.Close()
		}
		r.Body.Close()
		if err != nil {
			return "", err
		}
	}
	return rel.Tag, nil
}

func verify(dir, file string) error {
	sums, err := os.ReadFile(filepath.Join(dir, "checksums.txt"))
	if err != nil {
		return err
	}
	data, err := os.ReadFile(filepath.Join(dir, file))
	if err != nil {
		return err
	}
	sum := sha256.Sum256(data)
	got := hex.EncodeToString(sum[:])
	for _, line := range strings.Split(string(sums), "\n") {
		f := strings.Fields(line)
		if len(f) == 2 && f[1] == file {
			if f[0] != got {
				return fmt.Errorf("la suma SHA-256 de %s no coincide: descarga corrupta o manipulada", file)
			}
			return nil
		}
	}
	return fmt.Errorf("%s no aparece en checksums.txt", file)
}

// Build: versión y repositorio de releases de este binario (los fija main).
var Build struct{ Version, Repo string }

// UpdateRepo: el repositorio de releases (AGENTBUS_REPO tiene prioridad).
func UpdateRepo() string {
	if v := os.Getenv("AGENTBUS_REPO"); v != "" {
		return v
	}
	return Build.Repo
}

// Update descarga el último release, verifica su suma, reemplaza el binario y
// vuelve a ejecutar `install` con la versión nueva.
func Update(repo, current string) error {
	tag, updated, err := update(repo, current, os.Stdout, true)
	if err != nil {
		return err
	}
	if !updated {
		fmt.Printf("Ya tienes la última versión (%s).\n", current)
		return nil
	}
	fmt.Printf("agentbus actualizado: %s → %s\n", current, tag)
	return nil
}

// update hace la actualización y escribe en out la salida de `install`. Con
// allowOlder = false solo instala versiones más nuevas que la actual (nunca baja de
// versión, p. ej. desde una compilación local).
func update(repo, current string, out io.Writer, allowOlder bool) (string, bool, error) {
	if repo == "" {
		return "", false, fmt.Errorf("no sé de qué repositorio actualizar: define AGENTBUS_REPO=org/agentbus")
	}
	tmp, err := os.MkdirTemp("", "agentbus-update-")
	if err != nil {
		return "", false, err
	}
	defer os.RemoveAll(tmp)
	asset := assetName()
	tag, err := download(repo, tmp, asset, "checksums.txt")
	if err != nil {
		return "", false, err
	}
	if tag != "" && (strings.TrimPrefix(tag, "v") == strings.TrimPrefix(current, "v") || (!allowOlder && !Newer(tag, current))) {
		return tag, false, nil
	}
	if err := verify(tmp, asset); err != nil {
		return "", false, err
	}
	exe := Exe()
	newPath := exe + ".new"
	data, err := os.ReadFile(filepath.Join(tmp, asset))
	if err != nil {
		return "", false, err
	}
	if err := os.WriteFile(newPath, data, 0o755); err != nil {
		return "", false, fmt.Errorf("no puedo escribir en %s: %w", filepath.Dir(exe), err)
	}
	if runtime.GOOS == "windows" {
		// Un .exe en uso no se puede sobrescribir, pero sí renombrar.
		old := exe + ".old"
		_ = os.Remove(old)
		if err := os.Rename(exe, old); err != nil {
			return "", false, err
		}
	}
	if err := os.Rename(newPath, exe); err != nil {
		return "", false, err
	}
	cmd := exec.Command(exe, "install", "--quiet")
	cmd.Stdout, cmd.Stderr = out, out
	return tag, true, cmd.Run()
}

// Newer indica si la versión a es posterior a b (semver: vX.Y.Z[-pre]; una
// versión con sufijo, como v1.2.0-local, es anterior a v1.2.0).
func Newer(a, b string) bool {
	pa, preA, okA := semver(a)
	pb, preB, okB := semver(b)
	if !okA || !okB {
		return false
	}
	for i := range pa {
		if pa[i] != pb[i] {
			return pa[i] > pb[i]
		}
	}
	switch {
	case preA == preB:
		return false
	case preA == "":
		return true
	case preB == "":
		return false
	}
	return preA > preB
}

func semver(v string) ([3]int, string, bool) {
	var n [3]int
	v = strings.TrimPrefix(strings.TrimSpace(v), "v")
	core, pre, _ := strings.Cut(v, "-")
	core, _, _ = strings.Cut(core, "+")
	parts := strings.Split(core, ".")
	if len(parts) != 3 {
		return n, "", false
	}
	for i, p := range parts {
		x, err := strconv.Atoi(p)
		if err != nil {
			return n, "", false
		}
		n[i] = x
	}
	return n, pre, true
}

// AutoUpdateDisabled: compilaciones sin versión, sin repositorio, o con
// AGENTBUS_NO_AUTOUPDATE=1.
func AutoUpdateDisabled() bool {
	return os.Getenv("AGENTBUS_NO_AUTOUPDATE") != "" || UpdateRepo() == "" || Build.Version == "" || Build.Version == "dev"
}

// updatePossible: esta compilación podría auto-actualizarse si no estuviera
// desactivada por la persona (tiene versión y repositorio).
func updatePossible() bool {
	return UpdateRepo() != "" && Build.Version != "" && Build.Version != "dev"
}

// La configuración de actualización se guarda en ~/.agentbus/config.json,
// clave "update": {"interval": "1h"} o {"disabled": true} (ver `agentbus
// autoupdate`). Las variables AGENTBUS_UPDATE_INTERVAL y
// AGENTBUS_NO_AUTOUPDATE tienen prioridad sobre el archivo.
func updateConfig() map[string]any {
	m, _ := paths.ConfigGet("update").(map[string]any)
	return m
}

func updateConfigDisabled() bool {
	b, _ := updateConfig()["disabled"].(bool)
	return b
}

func updateConfigInterval() string {
	s, _ := updateConfig()["interval"].(string)
	return s
}

// updateOff: la persona desactivó la actualización automática (por variable de
// entorno o por configuración). byEnv indica que fue por AGENTBUS_NO_AUTOUPDATE.
func updateOff() (disabled, byEnv bool) {
	if os.Getenv("AGENTBUS_NO_AUTOUPDATE") != "" {
		return true, true
	}
	return updateConfigDisabled(), false
}

// UpdateInterval: cada cuánto se comprueba si hay una versión nueva (solo se
// pide la etiqueta; la descarga, que es lo pesado, ocurre solo si la hay).
// Se cambia con `agentbus autoupdate` o con AGENTBUS_UPDATE_INTERVAL.
const UpdateInterval = 15 * time.Minute

func updateCheckInterval() time.Duration {
	if v := os.Getenv("AGENTBUS_UPDATE_INTERVAL"); v != "" {
		if d, err := time.ParseDuration(v); err == nil && d > 0 {
			return d
		}
	}
	if v := updateConfigInterval(); v != "" {
		if d, err := time.ParseDuration(v); err == nil && d > 0 {
			return d
		}
	}
	return UpdateInterval
}

// UpdateSetting devuelve el intervalo de comprobación efectivo y si la
// actualización automática está desactivada por la persona.
func UpdateSetting() (interval time.Duration, disabled bool) {
	off, _ := updateOff()
	return updateCheckInterval(), off
}

// SetUpdateSetting guarda cada cuánto se comprueba e instala una versión
// nueva, o que no se haga (disabled).
func SetUpdateSetting(d time.Duration, disabled bool) error {
	if disabled {
		return paths.ConfigSet("update", map[string]any{"disabled": true})
	}
	return paths.ConfigSet("update", map[string]any{"interval": d.String()})
}

// ParseUpdateInterval interpreta el argumento de `agentbus autoupdate`:
// una duración ("15m", "1h", "24h"; mínimo un minuto) u "off" (también "no").
func ParseUpdateInterval(s string) (interval time.Duration, disabled bool, err error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "off", "no", "nunca", "never":
		return 0, true, nil
	}
	d, err := time.ParseDuration(s)
	if err != nil || d < time.Minute {
		return 0, false, fmt.Errorf("intervalo inválido %q (usa 15m, 30m, 1h, 3h, 6h, 24h u off)", s)
	}
	return d, false, nil
}

func updateLog() string { return filepath.Join(paths.Home(), "update.log") }

// AutoUpdate comprueba si hay una versión nueva y la instala, sin escribir en
// la terminal (lo hace `agentbus update --auto`, lanzado en segundo plano cada
// UpdateInterval al abrir un cliente). Con la auto-actualización desactivada
// (AGENTBUS_NO_AUTOUPDATE=1) no instala, pero deja el aviso en el registro y
// en `agentbus doctor`. Deja el resultado en ~/.agentbus/update.log.
func AutoUpdate() {
	if !updatePossible() {
		return
	}
	_ = os.MkdirAll(paths.Home(), 0o700)
	f, err := os.OpenFile(updateLog(), os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	os.Setenv("GH_PROMPT_DISABLED", "1")
	fmt.Fprintf(f, "%s buscando versión nueva de %s (actual %s)\n", time.Now().Format(time.RFC3339), UpdateRepo(), Build.Version)
	// Primero solo la etiqueta: barato, así se puede comprobar cada pocos
	// minutos. La descarga ocurre solo cuando hay una versión nueva.
	tag, err := latestTag(UpdateRepo())
	switch {
	case err != nil:
		fmt.Fprintf(f, "error: %v\n", err)
		return
	case !Newer(tag, Build.Version):
		fmt.Fprintf(f, "sin cambios (último release: %s)\n", tag)
		return
	}
	if off, _ := updateOff(); off {
		fmt.Fprintf(f, "hay una versión nueva (%s → %s) y la auto-actualización está desactivada: actualiza con `agentbus update`\n", Build.Version, tag)
		return
	}
	tag, updated, err := update(UpdateRepo(), Build.Version, f, false)
	switch {
	case err != nil:
		fmt.Fprintf(f, "error: %v\n", err)
	case updated:
		fmt.Fprintf(f, "actualizado: %s → %s\n", Build.Version, tag)
	default:
		fmt.Fprintf(f, "sin cambios (último release: %s)\n", tag)
	}
}

// LastUpdate devuelve la última línea del registro de actualización automática.
func LastUpdate() string {
	data, err := os.ReadFile(updateLog())
	if err != nil {
		return ""
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	return lines[len(lines)-1]
}

// spawnDetached lanza `agentbus <args>` desligado de este proceso (p. ej. la
// actualización automática), para no retrasar al cliente que se está abriendo.
func spawnDetached(args ...string) {
	cmd := exec.Command(Exe(), args...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = nil, nil, nil
	detach(cmd)
	if cmd.Start() == nil {
		_ = cmd.Process.Release()
	}
}
