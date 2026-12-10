package setup

import (
	"os"
	"path/filepath"
	"strconv"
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
	all, _ := clients.Load()
	if len(all) == 0 {
		return nil
	}
	added := ConfigureNew(all)
	RefreshShell(all, Exe())
	_ = library.Sync(all)
	touch(stamp)
	if due(filepath.Join(paths.Home(), "last-daily"), 24*time.Hour) {
		Daily()
	}
	return added
}

// MessageRetention: cuánto se guardan los mensajes ya leídos.
const MessageRetention = 30 * 24 * time.Hour

// Daily hace el mantenimiento diario: borra los mensajes leídos de hace más
// de 30 días y los agentes cerrados, y busca una versión nueva de agentbus en
// segundo plano.
func Daily() {
	if b, err := bus.Open(); err == nil {
		_, _ = b.Prune(MessageRetention)
	}
	_ = os.Remove(Exe() + ".old") // lo que dejó una actualización en Windows
	if !AutoUpdateDisabled() {
		spawnAutoUpdate()
	}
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
