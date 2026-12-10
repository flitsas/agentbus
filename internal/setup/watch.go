package setup

import (
	"os"
	"runtime"
	"strconv"
	"strings"
	"time"

	"agentbus/internal/bus"
	"agentbus/internal/proc"
)

// El vigilante de terminal (agentbus watch <agente>) despierta a un agente
// PASIVO que está parado en una terminal: una sesión de Claude Code, Cursor
// CLI o similar abierta directamente, sin la función de shell. Esos agentes
// reciben los mensajes por hooks, pero una sesión parada no lanza ninguno
// hasta que la persona escribe. El vigilante vigila el buzón y, cuando llega
// un mensaje con la sesión libre, escribe el aviso en el terminal del cliente
// como si la persona lo hubiera tecleado.
//
// No se usa en Windows (ConPTY no se puede escribir desde fuera) ni en
// clientes gráficos sin terminal (IDE): ahí sigue la notificación del sistema.
// Se desactiva con AGENTBUS_NO_TTY_INJECT=1.

// EnsureWatcher lanza el vigilante de un agente pasivo si no hay uno vivo.
// Lo llaman los hooks, así que debe ser rápido y nunca fallar ruidosamente.
func EnsureWatcher(b *bus.Bus, a *bus.Agent) {
	if a.Delivery != "passive" || runtime.GOOS == "windows" {
		return
	}
	if os.Getenv("AGENTBUS_DISABLE") != "" || os.Getenv("AGENTBUS_NO_TTY_INJECT") != "" {
		return
	}
	pid := a.ClientPID
	if pid <= 0 {
		pid = a.PID
	}
	if tty, _ := proc.TTY(pid); tty == "" {
		return // cliente gráfico sin terminal: la notificación del sistema ya avisa
	}
	lock := b.StatePath(a.ID, ".watch")
	if data, err := os.ReadFile(lock); err == nil {
		if n, _ := strconv.Atoi(strings.TrimSpace(string(data))); proc.Alive(n) {
			return
		}
	}
	spawnDetached("watch", a.ID)
}

// Watch es el proceso vigilante (uso interno: `agentbus watch <agente>`).
// Termina cuando el agente se cierra o deja de ser pasivo.
func Watch(id string) {
	if err := bus.ValidID(id); err != nil {
		return
	}
	b, err := bus.Open()
	if err != nil {
		return
	}
	lock := b.StatePath(id, ".watch")
	if data, err := os.ReadFile(lock); err == nil {
		if n, _ := strconv.Atoi(strings.TrimSpace(string(data))); n != os.Getpid() && proc.Alive(n) {
			return // ya hay un vigilante
		}
	}
	if err := os.WriteFile(lock, []byte(strconv.Itoa(os.Getpid())), 0o600); err != nil {
		return
	}
	defer os.Remove(lock)
	b.Trace(id, "vigilante de terminal iniciado")
	notified := map[string]bool{}
	for {
		a, err := b.Agent(id)
		if err != nil || !a.Alive() || a.Delivery != "passive" {
			return
		}
		pending, _ := b.Pending(id)
		fresh := false
		for _, m := range pending {
			if !notified[m.ID] {
				notified[m.ID] = true
				fresh = true
			}
		}
		if fresh {
			wake(b, a, pending)
		}
		time.Sleep(time.Second)
	}
}

// wake escribe el aviso en el terminal del cliente si está parado y nadie se
// lo ha dado ya. Seguridad: solo con estado "idle" informado por un hook (hay
// un prompt libre), solo si el cliente sigue en primer plano en su terminal y
// solo si un hook no anunció ya ese mismo grupo de mensajes.
func wake(b *bus.Bus, a *bus.Agent, pending []bus.Message) {
	if b.GetState(a.ID).State != "idle" {
		return // busy o waiting: se lo dirá el hook al terminar el turno
	}
	if b.Announced(a.ID, pending) {
		return // el hook de fin de turno ya se lo dijo
	}
	pid := a.ClientPID
	if pid <= 0 {
		pid = a.PID
	}
	tty, fg := proc.TTY(pid)
	if tty == "" || !fg {
		return
	}
	// Pausa por si el mensaje llegó justo cuando acababa un turno (el hook de
	// fin de turno tarda un instante en escribir su estado y su anuncio).
	time.Sleep(1200 * time.Millisecond)
	if b.GetState(a.ID).State != "idle" || b.Announced(a.ID, pending) {
		return
	}
	if tty, fg = proc.TTY(pid); tty == "" || !fg {
		return
	}
	if err := injectTTY(tty, bus.Notice(a.ID, pending)); err != nil {
		b.Trace(a.ID, "no se pudo escribir el aviso en %s: %v", tty, err)
		return
	}
	b.Trace(a.ID, "aviso escrito en %s (%d mensaje(s))", tty, len(pending))
}
