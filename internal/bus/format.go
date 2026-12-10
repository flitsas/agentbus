package bus

import (
	"bufio"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

// GitSnapshot captura rama, commit y si hay cambios sin confirmar en dir.
func GitSnapshot(dir string) *GitInfo {
	run := func(args ...string) string {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		out, err := cmd.Output()
		if err != nil {
			return ""
		}
		return strings.TrimSpace(string(out))
	}
	root := run("rev-parse", "--show-toplevel")
	if root == "" {
		return nil
	}
	return &GitInfo{
		Repo:   root,
		Branch: run("rev-parse", "--abbrev-ref", "HEAD"),
		Commit: run("rev-parse", "--short", "HEAD"),
		Dirty:  run("status", "--porcelain") != "",
	}
}

func list(sb *strings.Builder, title string, items []string) {
	if len(items) == 0 {
		return
	}
	fmt.Fprintf(sb, "\n## %s\n", title)
	for _, it := range items {
		fmt.Fprintf(sb, "- %s\n", it)
	}
}

// HandoffMarkdown convierte un handoff en Markdown legible (también es el
// formato de `agentbus handoff export`, pensado para versionarse en git).
func HandoffMarkdown(from string, h *Handoff, at time.Time) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "# Handoff: %s\n\n", h.Goal)
	fmt.Fprintf(&sb, "- De: %s\n- Fecha: %s\n", from, at.Local().Format("2006-01-02 15:04"))
	if g := h.Git; g != nil {
		var parts []string
		if g.Branch != "" && g.Branch != "HEAD" {
			parts = append(parts, "rama `"+g.Branch+"`")
		}
		if g.Commit != "" {
			parts = append(parts, "commit `"+g.Commit+"`")
		} else {
			parts = append(parts, "sin commits")
		}
		if g.Dirty {
			parts = append(parts, "con cambios sin commit")
		}
		fmt.Fprintf(&sb, "- Git: %s\n", strings.Join(parts, ", "))
	}
	list(&sb, "Hecho", h.Done)
	list(&sb, "Siguiente", h.Next)
	list(&sb, "Decisiones", h.Decisions)
	list(&sb, "Archivos", h.Files)
	list(&sb, "Restricciones", h.Constraints)
	if strings.TrimSpace(h.Notes) != "" {
		fmt.Fprintf(&sb, "\n## Notas\n%s\n", strings.TrimSpace(h.Notes))
	}
	return sb.String()
}

// ParseHandoffMarkdown lee el formato generado por HandoffMarkdown (o uno
// escrito a mano con los mismos encabezados).
func ParseHandoffMarkdown(text string) (*Handoff, string) {
	h := &Handoff{}
	from := ""
	section := ""
	var notes []string
	sc := bufio.NewScanner(strings.NewReader(text))
	sc.Buffer(make([]byte, 1024*1024), 1024*1024)
	for sc.Scan() {
		line := strings.TrimRight(sc.Text(), " \t\r")
		switch {
		case strings.HasPrefix(line, "# "):
			h.Goal = strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(line, "# "), "Handoff:"))
			section = ""
		case strings.HasPrefix(line, "## "):
			section = strings.ToLower(strings.TrimSpace(line[3:]))
		case section == "" && strings.HasPrefix(line, "- De: "):
			from = strings.TrimSpace(line[len("- De: "):])
		case section == "notas" || section == "notes":
			notes = append(notes, line)
		case strings.HasPrefix(line, "- ") || strings.HasPrefix(line, "* "):
			item := strings.TrimSpace(line[2:])
			switch section {
			case "hecho", "done":
				h.Done = append(h.Done, item)
			case "siguiente", "next":
				h.Next = append(h.Next, item)
			case "decisiones", "decisions":
				h.Decisions = append(h.Decisions, item)
			case "archivos", "files":
				h.Files = append(h.Files, item)
			case "restricciones", "constraints":
				h.Constraints = append(h.Constraints, item)
			}
		}
	}
	h.Notes = strings.TrimSpace(strings.Join(notes, "\n"))
	return h, from
}

// Render devuelve el mensaje como texto para el agente que lo recibe.
func (m Message) Render() string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "--- Mensaje %s | de %s | %s ---\n", m.ID, m.From, m.Kind)
	if m.Cwd != "" {
		fmt.Fprintf(&sb, "Directorio del remitente: %s\n", m.Cwd)
	}
	if m.Text != "" {
		sb.WriteString(m.Text)
		sb.WriteString("\n")
	}
	if m.Handoff != nil {
		sb.WriteString(HandoffMarkdown(m.From, m.Handoff, m.CreatedAt))
	}
	return sb.String()
}

// Notice es el aviso de una línea que se le da a un agente con mensajes
// pendientes (escrito en su entrada o devuelto por un hook).
func Notice(id string, pending []Message) string {
	var from []string
	seen := map[string]bool{}
	for _, m := range pending {
		k := m.From + ": " + m.Kind
		if !seen[k] {
			seen[k] = true
			from = append(from, k)
		}
	}
	return fmt.Sprintf("[agentbus] %d mensaje(s) nuevo(s) para %s (%s). Llama a la herramienta bus_inbox con as=\"%s\" y continúa con lo que piden.",
		len(pending), id, strings.Join(from, ", "), id)
}
