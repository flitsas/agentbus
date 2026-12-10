package library

import (
	"os"
	"path/filepath"
	"strings"

	"agentbus/internal/cfgfile"
)

// Conversión de las reglas y agentes de .flitai al formato de proyecto de cada
// cliente. Una regla de .flitai/rules es Markdown con frontmatter opcional:
//
//	---
//	description: cálculo de precios       (opcional)
//	globs: src/billing/**, src/prices/**  (opcional: solo al tocar esos archivos)
//	---
//	Los precios se calculan siempre en PricingService.
//
// Sin globs, la regla se aplica siempre.
type rule struct {
	desc  string
	globs []string
	body  string
}

func readRule(src string) (rule, error) {
	data, err := os.ReadFile(src)
	if err != nil {
		return rule{}, err
	}
	a := ParseAgent(strings.TrimPrefix(string(data), "\xef\xbb\xbf"))
	g := splitList(a.Meta["globs"])
	if len(g) == 0 {
		g = splitList(a.Meta["paths"])
	}
	return rule{desc: a.Meta["description"], globs: g, body: a.Body}, nil
}

func writeText(target, text string) error {
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}
	return cfgfile.WriteAtomic(target, []byte(text), 0o644)
}

// writeRule genera la regla en el formato del cliente:
//   - claude: .claude/rules/<n>.md, con `paths:` si tiene globs.
//   - cursor: .cursor/rules/<n>.mdc, con alwaysApply o globs.
//   - antigravity: .agents/rules/<n>.md, con trigger always_on o glob.
//   - markdown: copia tal cual.
func writeRule(format, src, target string) error {
	if format == "markdown" || format == "" {
		data, err := os.ReadFile(src)
		if err != nil {
			return err
		}
		return writeText(target, string(data))
	}
	r, err := readRule(src)
	if err != nil {
		return err
	}
	var fm []string
	switch format {
	case "claude":
		if len(r.globs) > 0 {
			fm = append(fm, "paths:")
			for _, g := range r.globs {
				fm = append(fm, `  - "`+strings.ReplaceAll(g, `"`, `\"`)+`"`)
			}
		}
	case "cursor":
		if r.desc != "" {
			fm = append(fm, "description: "+r.desc)
		}
		if len(r.globs) > 0 {
			fm = append(fm, "globs: "+strings.Join(r.globs, ","), "alwaysApply: false")
		} else {
			fm = append(fm, "alwaysApply: true")
		}
	case "antigravity":
		if len(r.globs) > 0 {
			var gs []string
			for _, g := range r.globs {
				// Antigravity compara con rutas absolutas: un patrón relativo al
				// proyecto necesita **/ delante.
				if !strings.HasPrefix(g, "**/") && !strings.HasPrefix(g, "/") {
					g = "**/" + g
				}
				gs = append(gs, g)
			}
			fm = append(fm, "trigger: glob", "globs: "+strings.Join(gs, ", "))
		} else {
			fm = append(fm, "trigger: always_on")
		}
		if r.desc != "" {
			fm = append(fm, "description: "+r.desc)
		}
	}
	text := r.body + "\n"
	if len(fm) > 0 {
		text = "---\n" + strings.Join(fm, "\n") + "\n---\n\n" + text
	}
	return writeText(target, text)
}

// Herramientas de Claude → herramientas de los agentes Markdown de
// Antigravity (según su propia guía de migración).
var claudeToAntigravityMD = map[string][]string{
	"Read": {"read_file"}, "Glob": {"read_file"}, "Grep": {"read_file"}, "LS": {"read_file"},
	"Edit": {"edit_file"}, "MultiEdit": {"edit_file"},
	"Write":     {"write_file"},
	"Bash":      {"run_command", "manage_task"},
	"WebSearch": {"search_web"}, "WebFetch": {"search_web"},
}

var antigravityMDAllTools = []string{"read_file", "edit_file", "write_file", "run_command", "manage_task", "search_web"}

// writeAntigravityMD genera un agente Markdown de Antigravity
// (.agents/agents/<n>.md): subagente, con las herramientas traducidas. Sin
// `tools` en el original (todas) se dan todas: si se omitieran, Antigravity
// solo daría unas pocas de lectura.
func writeAntigravityMD(src, target string) error {
	data, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	a := ParseAgent(strings.TrimPrefix(string(data), "\xef\xbb\xbf"))
	name := a.Meta["name"]
	if name == "" {
		name = strings.TrimSuffix(filepath.Base(src), ".md")
	}
	desc := a.Meta["description"]
	if desc == "" {
		desc = "Agente " + name
	}
	tools := splitList(a.Meta["antigravity-tools"])
	if len(tools) == 0 {
		if claude := splitList(a.Meta["tools"]); len(claude) == 0 {
			tools = antigravityMDAllTools
		} else {
			seen := map[string]bool{}
			for _, t := range claude {
				for _, x := range claudeToAntigravityMD[t] {
					if !seen[x] {
						seen[x] = true
						tools = append(tools, x)
					}
				}
			}
		}
	}
	text := "---\nname: " + name + "\ndescription: " + yamlString(desc) +
		"\nsubagent: true\nmainAgent: false\ntools: [" + strings.Join(tools, ", ") + "]\n---\n\n" + a.Body + "\n"
	return writeText(target, text)
}

// yamlString deja un valor de una línea tal cual o, si tiene caracteres que
// YAML interpretaría, entre comillas.
func yamlString(s string) string {
	if strings.ContainsAny(s, ":#'\"{}[]&*!|>%@`") || strings.HasPrefix(s, "-") || strings.HasPrefix(s, "?") {
		return `"` + strings.ReplaceAll(strings.ReplaceAll(s, `\`, `\\`), `"`, `\"`) + `"`
	}
	return s
}
