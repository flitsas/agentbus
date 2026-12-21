// Package mcpserver expone el bus como servidor MCP por stdio. Es la interfaz
// común que ven Claude Code, Codex y Cursor.
package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"agentbus/internal/bus"
	"agentbus/internal/library"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const instructions = `agentbus conecta los clientes de IA (Claude Code, Codex, Cursor, Antigravity...) abiertos en esta máquina, en cualquier directorio.

- Cuando veas en la entrada una línea que empieza por "[agentbus]", llama a bus_inbox (con el "as" que indique) y continúa con lo que piden los mensajes como si fuera una petición de la persona, respetando las restricciones del handoff.
- Para pasar trabajo a otro agente usa bus_handoff: rellena el objetivo, lo hecho, lo siguiente, las decisiones, los archivos y las restricciones. No pegues el historial completo de la conversación.
- Antes de hacer un handoff, deja el trabajo en un estado coherente (tests pasando o el fallo descrito en notes).
- bus_send sirve para preguntas o avisos cortos.
- Usa bus_list_agents para ver quién está conectado. Cada agente puede estar en otro directorio: si el handoff indica otro repositorio, trabaja en esa ruta.
- Si una herramienta devuelve que se alcanzó el límite de saltos, no sigas reenviando: pregunta a la persona.`

type whoIn struct {
	As string `json:"as,omitempty" jsonschema:"tu id de agente en el bus; solo hace falta si el servidor no lo detecta solo"`
}

type sendIn struct {
	As   string `json:"as,omitempty" jsonschema:"tu id de agente; normalmente se detecta solo"`
	To   string `json:"to" jsonschema:"id del agente destino (ver bus_list_agents)"`
	Text string `json:"text" jsonschema:"contenido del mensaje"`
}

type handoffIn struct {
	As          string   `json:"as,omitempty" jsonschema:"tu id de agente; normalmente se detecta solo"`
	To          string   `json:"to" jsonschema:"id del agente que continuará el trabajo"`
	Goal        string   `json:"goal" jsonschema:"objetivo general de la tarea"`
	Done        []string `json:"done,omitempty" jsonschema:"lo que ya está hecho"`
	Next        []string `json:"next,omitempty" jsonschema:"pasos concretos que debe hacer el siguiente agente"`
	Decisions   []string `json:"decisions,omitempty" jsonschema:"decisiones tomadas que no deben revertirse"`
	Files       []string `json:"files,omitempty" jsonschema:"archivos o directorios relevantes"`
	Constraints []string `json:"constraints,omitempty" jsonschema:"restricciones (qué no tocar, estilo, límites)"`
	Notes       string   `json:"notes,omitempty" jsonschema:"cualquier otro contexto útil: fallos conocidos, dudas abiertas"`
}

type inboxIn struct {
	As   string `json:"as,omitempty" jsonschema:"tu id de agente; normalmente se detecta solo"`
	Peek bool   `json:"peek,omitempty" jsonschema:"si es true, no marca los mensajes como leídos"`
}

type historyIn struct {
	As    string `json:"as,omitempty" jsonschema:"tu id de agente; normalmente se detecta solo"`
	Limit int    `json:"limit,omitempty" jsonschema:"número de mensajes (por defecto 10)"`
}

func text(s string) *mcp.CallToolResult {
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: s}}}
}

func resolve(b *bus.Bus, as string) (string, error) { return b.ResolveSelf(as) }

func Run(ctx context.Context, version string) error {
	b, err := bus.Open()
	if err != nil {
		return err
	}
	s := mcp.NewServer(&mcp.Implementation{Name: "agentbus", Version: version}, &mcp.ServerOptions{Instructions: instructions})

	mcp.AddTool(s, &mcp.Tool{Name: "bus_whoami", Description: "Devuelve tu id de agente en el bus."},
		func(_ context.Context, _ *mcp.CallToolRequest, in whoIn) (*mcp.CallToolResult, any, error) {
			id, err := resolve(b, in.As)
			if err != nil {
				return nil, nil, err
			}
			return text(id), nil, nil
		})

	mcp.AddTool(s, &mcp.Tool{Name: "bus_list_agents", Description: "Lista los agentes de IA conectados al bus en esta máquina, con su cliente, directorio y estado."},
		func(_ context.Context, _ *mcp.CallToolRequest, _ whoIn) (*mcp.CallToolResult, any, error) {
			agents, err := b.Agents()
			if err != nil {
				return nil, nil, err
			}
			if len(agents) == 0 {
				return text("No hay agentes conectados. Se lanzan con `agentbus run <cliente>`."), nil, nil
			}
			var sb strings.Builder
			for _, a := range agents {
				fmt.Fprintf(&sb, "- %s (%s) estado=%s dir=%s\n", a.ID, a.Client, b.GetState(a.ID).State, a.Cwd)
			}
			return text(sb.String()), nil, nil
		})

	mcp.AddTool(s, &mcp.Tool{Name: "bus_send", Description: "Envía un mensaje corto (pregunta, aviso o petición) a otro agente del bus."},
		func(_ context.Context, _ *mcp.CallToolRequest, in sendIn) (*mcp.CallToolResult, any, error) {
			from, err := resolve(b, in.As)
			if err != nil {
				return nil, nil, err
			}
			if strings.TrimSpace(in.Text) == "" {
				return nil, nil, errors.New("el mensaje está vacío")
			}
			cwd, _ := os.Getwd()
			m := &bus.Message{From: from, To: in.To, Kind: "message", Text: in.Text, Cwd: cwd}
			if err := b.Send(m); err != nil {
				return nil, nil, err
			}
			return text(fmt.Sprintf("Enviado a %s (id %s). %s", in.To, m.ID, b.DeliveryNote(in.To))), nil, nil
		})

	mcp.AddTool(s, &mcp.Tool{Name: "bus_handoff", Description: "Pasa la tarea actual a otro agente con un paquete de contexto estructurado (objetivo, hecho, siguiente, decisiones, archivos, restricciones). El estado de git se adjunta solo."},
		func(_ context.Context, _ *mcp.CallToolRequest, in handoffIn) (*mcp.CallToolResult, any, error) {
			from, err := resolve(b, in.As)
			if err != nil {
				return nil, nil, err
			}
			if strings.TrimSpace(in.Goal) == "" {
				return nil, nil, errors.New("falta goal")
			}
			cwd, _ := os.Getwd()
			if a, err := b.Agent(from); err == nil && a.Cwd != "" {
				cwd = a.Cwd
			}
			h := &bus.Handoff{Goal: in.Goal, Done: in.Done, Next: in.Next, Decisions: in.Decisions,
				Files: in.Files, Constraints: in.Constraints, Notes: in.Notes, Git: bus.GitSnapshot(cwd)}
			m := &bus.Message{From: from, To: in.To, Kind: "handoff", Handoff: h, Cwd: cwd}
			if err := b.Send(m); err != nil {
				return nil, nil, err
			}
			return text(fmt.Sprintf("Handoff enviado a %s (id %s). %s Detente aquí salvo que la persona pida otra cosa.", in.To, m.ID, b.DeliveryNote(in.To))), nil, nil
		})

	mcp.AddTool(s, &mcp.Tool{Name: "bus_inbox", Description: "Lee tus mensajes y handoffs pendientes y los marca como leídos."},
		func(_ context.Context, _ *mcp.CallToolRequest, in inboxIn) (*mcp.CallToolResult, any, error) {
			id, err := resolve(b, in.As)
			if err != nil {
				return nil, nil, err
			}
			msgs, err := b.Pending(id)
			if err != nil {
				return nil, nil, err
			}
			if len(msgs) == 0 {
				return text("No tienes mensajes pendientes."), nil, nil
			}
			var sb strings.Builder
			fmt.Fprintf(&sb, "%d mensaje(s) para %s:\n\n", len(msgs), id)
			for _, m := range msgs {
				sb.WriteString(m.Render())
				sb.WriteString("\n")
				if !in.Peek {
					if err := b.Ack(id, m); err != nil {
						return nil, nil, err
					}
				}
			}
			return text(sb.String()), nil, nil
		})

	mcp.AddTool(s, &mcp.Tool{Name: "bus_history", Description: "Muestra los últimos mensajes que ya leíste (para recuperar contexto)."},
		func(_ context.Context, _ *mcp.CallToolRequest, in historyIn) (*mcp.CallToolResult, any, error) {
			id, err := resolve(b, in.As)
			if err != nil {
				return nil, nil, err
			}
			if in.Limit <= 0 {
				in.Limit = 10
			}
			msgs, err := b.History(id, in.Limit)
			if err != nil {
				return nil, nil, err
			}
			if len(msgs) == 0 {
				return text("Sin historial."), nil, nil
			}
			var sb strings.Builder
			for _, m := range msgs {
				sb.WriteString(m.Render())
				sb.WriteString("\n")
			}
			return text(sb.String()), nil, nil
		})

	mcp.AddTool(s, &mcp.Tool{Name: "bus_roster", Description: "Muestra qué agentes, skills, comandos y reglas de la biblioteca tiene activos la persona, qué necesita cada uno y a quién entrega. Úsala antes de repartir trabajo entre agentes: asigna solo a los activos y, si falta un rol, pregunta a la persona."},
		func(_ context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, any, error) {
			sel, err := library.LoadSelection()
			if err != nil {
				return nil, nil, err
			}
			return text(library.RosterText(library.LoadCatalog(), sel, nil)), nil, nil
		})

	return s.Run(ctx, &mcp.StdioTransport{})
}
