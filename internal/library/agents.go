package library

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"agentbus/internal/cfgfile"
)

// Agent es un agente de la biblioteca: Markdown con frontmatter simple
//
//	---
//	name: revisor
//	description: Revisa cambios buscando bugs
//	tools: Read, Grep, Bash            (nombres de Claude; se traducen si hace falta)
//	antigravity-tools: view_file, ...  (opcional: lista exacta para Antigravity)
//	category / needs / next            (opcionales: ver Item)
//	---
//	Instrucciones del agente...
type Agent struct {
	Meta map[string]string
	Keys []string // orden original
	Body string
}

// blockLists son las claves que también admiten una lista YAML en varias líneas:
//
//	category:
//	  - diseno
//	  - desarrollo
var blockLists = map[string]bool{"category": true, "needs": true, "next": true}

func ParseAgent(text string) Agent {
	a := Agent{Meta: map[string]string{}}
	text = strings.ReplaceAll(text, "\r\n", "\n")
	if !strings.HasPrefix(text, "---\n") {
		a.Body = strings.TrimSpace(text)
		return a
	}
	rest := text[4:]
	end := strings.Index(rest, "\n---")
	if end < 0 {
		a.Body = strings.TrimSpace(text)
		return a
	}
	last := ""
	for _, line := range strings.Split(rest[:end], "\n") {
		if item, ok := strings.CutPrefix(strings.TrimSpace(line), "- "); ok && blockLists[last] {
			if a.Meta[last] != "" {
				a.Meta[last] += ", "
			}
			a.Meta[last] += strings.Trim(strings.TrimSpace(item), `"'`)
			continue
		}
		k, v, ok := strings.Cut(line, ":")
		if !ok || strings.HasPrefix(line, " ") {
			continue
		}
		k = strings.TrimSpace(k)
		v = strings.Trim(strings.TrimSpace(v), `"'`)
		a.Meta[k] = v
		a.Keys = append(a.Keys, k)
		last = k
	}
	body := rest[end+4:]
	if i := strings.IndexByte(body, '\n'); i >= 0 {
		body = body[i+1:]
	} else {
		body = ""
	}
	a.Body = strings.TrimSpace(body)
	return a
}

func (a Agent) Markdown() string {
	var sb strings.Builder
	sb.WriteString("---\n")
	for _, k := range a.Keys {
		fmt.Fprintf(&sb, "%s: %s\n", k, a.Meta[k])
	}
	sb.WriteString("---\n\n")
	sb.WriteString(a.Body)
	sb.WriteString("\n")
	return sb.String()
}

func splitList(s string) []string {
	var out []string
	for _, p := range strings.Split(strings.Trim(s, "[]"), ",") {
		if p = strings.Trim(strings.TrimSpace(p), `"'`); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// Herramientas de Claude → equivalentes en Antigravity.
var claudeToAntigravity = map[string][]string{
	"Read":      {"view_file"},
	"Write":     {"write_to_file"},
	"Edit":      {"replace_file_content"},
	"MultiEdit": {"replace_file_content"},
	"Glob":      {"list_dir"},
	"LS":        {"list_dir"},
	"Grep":      {"grep_search"},
	"Bash":      {"run_command"},
}

var antigravityDefaultTools = []string{"view_file", "write_to_file", "replace_file_content", "list_dir", "grep_search", "run_command"}

type agSection struct {
	Title   string `json:"title"`
	Content string `json:"content"`
}

type agFile struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Hidden      bool   `json:"hidden"`
	Config      struct {
		CustomAgent struct {
			SystemPromptSections []agSection `json:"systemPromptSections"`
			ToolNames            []string    `json:"toolNames,omitempty"`
			SystemPromptConfig   struct {
				IncludeSections []string `json:"includeSections,omitempty"`
			} `json:"systemPromptConfig"`
		} `json:"customAgent"`
	} `json:"config"`
}

// writeAntigravity genera <dir>/agent.json a partir del Markdown de la biblioteca.
func writeAntigravity(src, dir string) error {
	data, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	a := ParseAgent(string(data))
	var f agFile
	f.Name = a.Meta["name"]
	if f.Name == "" {
		f.Name = strings.TrimSuffix(filepath.Base(src), ".md")
	}
	f.Description = a.Meta["description"]
	ca := &f.Config.CustomAgent
	ca.SystemPromptSections = []agSection{{Title: "Agent System Instructions", Content: a.Body}}
	switch {
	case a.Meta["antigravity-tools"] != "":
		ca.ToolNames = splitList(a.Meta["antigravity-tools"])
	case a.Meta["tools"] != "":
		seen := map[string]bool{}
		for _, t := range splitList(a.Meta["tools"]) {
			for _, g := range claudeToAntigravity[t] {
				if !seen[g] {
					seen[g] = true
					ca.ToolNames = append(ca.ToolNames, g)
				}
			}
		}
	default:
		ca.ToolNames = antigravityDefaultTools
	}
	ca.SystemPromptConfig.IncludeSections = []string{"user_information", "skills", "messaging", "artifacts", "user_rules"}
	out, _ := json.MarshalIndent(f, "", "  ")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if err := cfgfile.WriteAtomic(filepath.Join(dir, "agent.json"), out, 0o644); err != nil {
		return err
	}
	return cfgfile.WriteAtomic(filepath.Join(dir, managedMarker), []byte("generado por agentbus desde "+src+"\n"), 0o644)
}

// antigravityToMarkdown convierte un agent.json de Antigravity al formato de la biblioteca.
func antigravityToMarkdown(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	var f agFile
	if err := json.Unmarshal(data, &f); err != nil {
		return "", fmt.Errorf("%s: %w", path, err)
	}
	a := Agent{Meta: map[string]string{}}
	set := func(k, v string) {
		if v != "" {
			a.Meta[k] = v
			a.Keys = append(a.Keys, k)
		}
	}
	set("name", f.Name)
	set("description", strings.ReplaceAll(f.Description, "\n", " "))
	set("antigravity-tools", strings.Join(f.Config.CustomAgent.ToolNames, ", "))
	var parts []string
	for _, s := range f.Config.CustomAgent.SystemPromptSections {
		parts = append(parts, s.Content)
	}
	a.Body = strings.Join(parts, "\n\n")
	return a.Markdown(), nil
}
