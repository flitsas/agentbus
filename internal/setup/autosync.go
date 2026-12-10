package setup

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"agentbus/internal/bus"
	"agentbus/internal/cfgfile"
	"agentbus/internal/clients"
	"agentbus/internal/library"
	"agentbus/internal/paths"
)

// RefreshShell regenera los scripts de la integración de shell (si está
// instalada) para que incluyan los clientes definidos después, p. ej. un JSON
// nuevo en <biblioteca>/clients. No toca los archivos de arranque, que ya
// cargan esos scripts. Devuelve si cambió algo (vale para terminales nuevas).
func RefreshShell(all []clients.Client, bin string) bool {
	if len(ShellInstalled()) == 0 {
		return false
	}
	changed := false
	for name, content := range scripts(all, bin) {
		p := filepath.Join(shellDir(), name)
		if old, err := os.ReadFile(p); err == nil && string(old) == content {
			continue
		}
		if cfgfile.WriteAtomic(p, []byte(content), 0o644) == nil {
			changed = true
		}
	}
	if fc := fishConf(); paths.Exists(fc) {
		data, _ := os.ReadFile(filepath.Join(shellDir(), "agentbus.fish"))
		_ = cfgfile.WriteAtomic(fc, data, 0o644)
	}
	return changed
}

// lockSync evita que dos procesos sincronicen a la vez (p. ej. varios clientes
// que arrancan juntos). Espera hasta wait; un bloqueo de hace más de dos
// minutos se considera abandonado.
func lockSync(wait time.Duration) (func(), bool) {
	p := filepath.Join(paths.Home(), "sync.lock")
	_ = os.MkdirAll(paths.Home(), 0o700)
	deadline := time.Now().Add(wait)
	for {
		f, err := os.OpenFile(p, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err == nil {
			_, _ = f.WriteString(strconv.Itoa(os.Getpid()))
			_ = f.Close()
			return func() { _ = os.Remove(p) }, true
		}
		if st, err := os.Stat(p); err == nil && time.Since(st.ModTime()) > 2*time.Minute {
			_ = os.Remove(p)
			continue
		}
		if time.Now().After(deadline) {
			return nil, false
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// AutoSync mantiene todo al día sin que nadie ejecute comandos:
//   - conecta los clientes instalados después de agentbus (MCP de agentbus y hooks),
//   - regenera las funciones de shell si hay clientes definidos nuevos,
//   - sincroniza la biblioteca en todos: skills, agentes, comandos, reglas y MCP,
//   - una vez al día, limpia los mensajes viejos y busca actualizaciones.
//
// La llaman `agentbus run`, al abrir un cliente desde la terminal, y `agentbus
// mcp`, que arranca con cada sesión de cualquier cliente conectado, también
// los IDE. Con minInterval > 0 no hace nada si la última sincronización es más
// reciente. Nunca escribe en la salida estándar. Devuelve los clientes nuevos.
func AutoSync(minInterval, wait time.Duration) []string {
	unlock, ok := lockSync(wait)
	if !ok {
		return nil
	}
	defer unlock()
	stamp := filepath.Join(paths.Home(), "last-sync")
	if st, err := os.Stat(stamp); err == nil && minInterval > 0 && time.Since(st.ModTime()) < minInterval {
		return nil
	}
	added := syncAll()
	touch(stamp)
	if !LibraryUpdateDisabled() && (library.IsGit() || library.TeamRepo() != "") &&
		due(filepath.Join(paths.Home(), "last-library"), LibraryInterval) {
		spawnDetached("library", "sync", "--auto")
	}
	// Versiones nuevas: cada pocos minutos (solo se pide la etiqueta). Con la
	// actualización desactivada también se comprueba, para dejar el aviso.
	if updatePossible() && due(filepath.Join(paths.Home(), "last-update"), updateCheckInterval()) {
		spawnDetached("update", "--auto")
	}
	if due(filepath.Join(paths.Home(), "last-daily"), 24*time.Hour) {
		Daily()
	}
	return added
}

// SyncProject enlaza la carpeta .flitai del proyecto que contiene dir (si la
// hay) en las carpetas de proyecto de los clientes instalados.
func SyncProject(dir string) {
	if library.FindProject(dir) == "" {
		return
	}
	all, _ := clients.Load()
	library.SyncProjectAt(dir, all)
}

// syncAll conecta los clientes nuevos, regenera el shell y enlaza la biblioteca.
func syncAll() []string {
	all, _ := clients.Load()
	if len(all) == 0 {
		return nil
	}
	added := ConfigureNew(all)
	RefreshShell(all, Exe())
	_ = library.Sync(all)
	return added
}

// LibraryInterval: cada cuánto se buscan cambios en el repo de la biblioteca.
const LibraryInterval = 4 * time.Hour

// LibraryUpdateDisabled: AGENTBUS_NO_LIBRARY_UPDATE=1 desactiva la
// actualización automática de la biblioteca (y su clonado automático).
func LibraryUpdateDisabled() bool { return os.Getenv("AGENTBUS_NO_LIBRARY_UPDATE") != "" }

func libraryLog() string { return filepath.Join(paths.Home(), "library.log") }

// LibraryAutoUpdate trae la biblioteca del equipo sin escribir en la terminal
// (lo hace `agentbus library sync --auto`, lanzado en segundo plano cada pocas
// horas al abrir un cliente): si aún no es un repo y no tiene nada propio, la
// clona; si ya lo es, hace git pull --ff-only. Si llegó algo, vuelve a enlazar
// todo en los clientes. Deja el resultado en ~/.agentbus/library.log.
func LibraryAutoUpdate() {
	if LibraryUpdateDisabled() {
		return
	}
	_ = os.MkdirAll(paths.Home(), 0o700)
	f, err := os.OpenFile(libraryLog(), os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	now := time.Now().Format(time.RFC3339)
	changed := false
	if library.IsGit() {
		changed, err = library.Update(true)
		switch {
		case err != nil:
			fmt.Fprintf(f, "%s error: %v\n", now, err)
		case changed:
			fmt.Fprintf(f, "%s actualizada desde git\n", now)
		default:
			fmt.Fprintf(f, "%s sin cambios\n", now)
		}
	} else {
		repo, err := library.AdoptTeam(true)
		switch {
		case errors.Is(err, library.ErrOwnContent):
			fmt.Fprintf(f, "%s aviso: la biblioteca tiene contenido propio y no se reemplaza por la del equipo (%s); usa `agentbus library clone`\n", now, library.TeamRepo())
		case err != nil:
			fmt.Fprintf(f, "%s error: %v\n", now, err)
		case repo != "":
			fmt.Fprintf(f, "%s clonada desde %s\n", now, repo)
			changed = true
		}
	}
	if !changed {
		return
	}
	if unlock, ok := lockSync(time.Minute); ok {
		defer unlock()
		syncAll()
	}
}

// LastLibraryUpdate devuelve el resultado de la última actualización automática
// de la biblioteca, y si fue un fallo o un aviso.
func LastLibraryUpdate() (line string, problem bool) {
	data, err := os.ReadFile(libraryLog())
	if err != nil {
		return "", false
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	line = lines[len(lines)-1]
	return line, strings.Contains(line, " error: ") || strings.Contains(line, " aviso: ")
}

// MessageRetention: cuánto se guardan los mensajes ya leídos.
const MessageRetention = 30 * 24 * time.Hour

// Daily hace el mantenimiento diario: borra los mensajes leídos de hace más
// de 30 días y los agentes cerrados, y limpia lo que dejan las actualizaciones.
func Daily() {
	if b, err := bus.Open(); err == nil {
		_, _ = b.Prune(MessageRetention)
	}
	_ = os.Remove(Exe() + ".old") // lo que dejó una actualización en Windows
}

// due indica si pasó interval desde la última vez y, si es así, lo apunta.
func due(stamp string, interval time.Duration) bool {
	if st, err := os.Stat(stamp); err == nil && time.Since(st.ModTime()) < interval {
		return false
	}
	touch(stamp)
	return true
}

func touch(p string) {
	now := time.Now()
	if err := os.Chtimes(p, now, now); err != nil {
		_ = os.WriteFile(p, nil, 0o600)
	}
}
