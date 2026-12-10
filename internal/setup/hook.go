package setup

import (
	"encoding/json"
	"io"
	"os"
	"strings"
	"time"

	"agentbus/internal/bus"
	"agentbus/internal/clients"
	"agentbus/internal/library"
	"agentbus/internal/proc"
)

// Hook recibe los eventos de los clientes (`agentbus hook <cliente> [evento]`)
// y hace tres cosas:
//
//  1. Actualiza el estado del agente (idle | busy | waiting) según el mapa
//     "events" de la definición del cliente. `agentbus run` solo escribe en el
//     cliente cuando está idle.
//  2. Si el cliente se abrió sin `agentbus run` (por ejemplo, Claude Code en el
//     IDE o Cursor gráfico), registra un agente "pasivo" para ese proceso.
//  3. A los agentes pasivos les entrega los mensajes por el propio hook:
//     contexto adicional en el prompt, o seguir trabajando al terminar el turno.
//
// Nunca debe fallar ni bloquear al cliente.
func Hook(args []string) {
	if len(args) == 0 {
		return
	}
	all, _ := clients.Load()
	var c clients.Client
	for _, x := range all {
		if x.ID == args[0] {
			c = x
		}
	}
	if c.ID == "" || len(c.Hooks) == 0 {
		return
	}
	// Un cliente puede tener varios motores con hooks distintos (Cursor IDE y
	// Cursor CLI): el evento indica cuál es.
	spec := c.Hooks[0]
	if len(args) > 1 {
		spec = c.Hooks.For(args[1])
	}
	format := spec.Format
	event := ""
	if len(args) > 1 && format != "codex-notify" {
		event = args[1]
	}

	payload := map[string]any{}
	if format == "codex-notify" {
		if len(args) > 1 {
			_ = json.Unmarshal([]byte(args[len(args)-1]), &payload)
		}
	} else {
		data, _ := io.ReadAll(io.LimitReader(stdinWithTimeout(), 1<<20))
		_ = json.Unmarshal(data, &payload)
	}
	str := func(keys ...string) string {
		for _, k := range keys {
			if s, ok := payload[k].(string); ok && s != "" {
				return s
			}
		}
		return ""
	}
	if format == "codex-notify" {
		event = str("type")
	}
	if event == "" {
		event = str("hook_event_name", "hookEventName")
	}

	var response any // respuesta JSON para el cliente
	switch format {
	case "cursor":
		response = map[string]any{}
		if event == "beforeSubmitPrompt" {
			response = map[string]any{"continue": true}
		}
	case "antigravity":
		response = map[string]any{} // Antigravity exige siempre un objeto JSON válido
	}
	defer func() {
		if response != nil {
			data, _ := json.Marshal(response)
			os.Stdout.Write(data)
		}
	}()

	// Otro cliente ejecutando nuestros hooks por compatibilidad (p. ej. Cursor
	// CLI lee ~/.claude/settings.json): se ignoran, porque ese cliente tiene
	// los suyos propios y si no se confundirían los agentes.
	// Y si comparten archivo de hooks (Antigravity CLI e IDE), cada uno se
	// queda solo con los suyos.
	if c.Identify.Rejects(payload) {
		return
	}
	if !c.Identify.Matches(payload) {
		for _, other := range all {
			if other.ID != c.ID && other.Identify.Matches(payload) {
				return
			}
		}
	}

	if os.Getenv("AGENTBUS_DISABLE") != "" {
		return
	}
	b, err := bus.Open()
	if err != nil {
		return
	}

	state := spec.Events[event]
	if state == "notification" {
		nt, msg := str("notification_type", "notificationType"), strings.ToLower(str("message"))
		switch {
		case nt == "permission_prompt" || strings.Contains(msg, "permission"):
			state = "waiting"
		case nt == "idle_prompt" || strings.Contains(msg, "waiting for your input"):
			state = "idle"
		default:
			state = ""
		}
	}

	cwd := str("cwd", "workspaceRoot")
	var roots []string
	for _, k := range []string{"workspace_roots", "workspacePaths"} {
		if list, ok := payload[k].([]any); ok {
			for _, x := range list {
				if s, ok := x.(string); ok && s != "" {
					roots = append(roots, s)
				}
			}
		}
	}
	if cwd == "" && len(roots) > 0 {
		cwd = roots[0]
	}
	if cwd == "" {
		cwd, _ = os.Getwd()
	}
	if state == "idle" || state == "busy" {
		// Al abrir una sesión o empezar un turno: enlazar el .flitai del proyecto.
		for _, dir := range append([]string{cwd}, roots...) {
			library.SyncProjectAt(dir, all)
		}
	}

	agent := findAgent(b, c.ID)
	if agent == nil {
		// Sin `agentbus run`: registrar un agente pasivo (solo en formatos que
		// permiten entregar mensajes desde el hook).
		if state == "end" || format == "codex-notify" {
			return
		}
		p, ok := proc.ClientAncestor()
		if !ok {
			return
		}
		a, err := b.RegisterPID("", c.ID, cwd, "passive", p.PID)
		if err != nil {
			return
		}
		a.ClientPID = p.PID
		a.Session = str("session_id", "sessionId", "conversation_id", "conversationId")
		_ = b.Save(a)
		agent = a
	}

	switch state {
	case "end":
		if agent.Delivery == "passive" {
			b.Unregister(agent.ID)
		}
		return
	case "idle", "busy", "waiting":
		_ = b.SetStateBy(agent.ID, state, c.ID+":"+event)
	}

	if agent.Delivery != "passive" {
		return // los agentes envueltos reciben los mensajes por `agentbus run`
	}
	// Un agente pasivo parado en una terminal no lanza ningún hook hasta que la
	// persona escribe: el vigilante le escribe el aviso en la terminal.
	EnsureWatcher(b, agent)
	pending, _ := b.Pending(agent.ID)
	if len(pending) == 0 {
		return
	}
	notice := bus.Notice(agent.ID, pending)
	// Al terminar el turno se le pide que siga para leer los mensajes, una sola
	// vez por cada grupo de mensajes: si no los lee, no se le insiste en bucle.
	once := func() bool { return !b.MarkDelivered(agent.ID, pending) }
	defer func() {
		if response != nil {
			if data, _ := json.Marshal(response); strings.Contains(string(data), "[agentbus]") {
				b.Trace(agent.ID, "aviso entregado por el hook %s:%s", c.ID, event)
			}
		}
	}()
	switch format {
	case "claude":
		switch event {
		case "SessionStart", "UserPromptSubmit":
			response = map[string]any{"hookSpecificOutput": map[string]any{"hookEventName": event, "additionalContext": notice}}
		case "Stop":
			active, _ := payload["stop_hook_active"].(bool)
			active2, _ := payload["stopHookActive"].(bool)
			reason := str("reason")
			// Cursor CLI también lanza Stop al cerrar la sesión: ahí no hay turno que seguir.
			if !active && !active2 && (reason == "" || reason == "end_turn") && once() {
				response = map[string]any{"decision": "block", "reason": notice}
			}
		}
	case "cursor":
		if event == "stop" {
			if n, _ := payload["loop_count"].(float64); n < 3 && once() {
				response = map[string]any{"followup_message": notice}
			}
		}
	case "antigravity":
		switch event {
		case "PreInvocation":
			// Primera llamada al modelo del turno: el aviso entra como mensaje de sistema.
			if n, _ := payload["invocationNum"].(float64); n == 0 {
				response = map[string]any{"injectSteps": []any{map[string]any{"systemMessage": map[string]any{"systemMessage": notice}}}}
			}
		case "Stop":
			// Solo al terminar normalmente (no si la persona lo canceló o hubo error).
			if r := str("terminationReason"); (r == "" || r == "NO_TOOL_CALL") && str("error") == "" && once() {
				response = map[string]any{"decision": "continue", "reason": notice}
			}
		}
	}
}

// findAgent: el agente al que pertenece este hook (variable de entorno heredada
// de `agentbus run` o árbol de procesos). Solo agentes de ese cliente: un
// Claude Code abierto dentro de Cursor tiene a Cursor entre sus procesos padre.
func findAgent(b *bus.Bus, clientID string) *bus.Agent {
	if id := os.Getenv("AGENTBUS_AGENT_ID"); id != "" {
		if a, err := b.Agent(id); err == nil && a.Client == clientID {
			return a
		}
	}
	all, _ := b.Agents()
	var agents []bus.Agent
	for _, a := range all {
		if a.Client == clientID {
			agents = append(agents, a)
		}
	}
	if a, ok := b.ByAncestry(agents); ok {
		return &a
	}
	return nil
}

// stdinWithTimeout evita quedarse colgado si el cliente no cierra stdin.
func stdinWithTimeout() io.Reader {
	pr, pw := io.Pipe()
	go func() {
		data, _ := io.ReadAll(os.Stdin)
		pw.Write(data)
		pw.Close()
	}()
	go func() {
		time.Sleep(2 * time.Second)
		pw.Close()
	}()
	return pr
}
