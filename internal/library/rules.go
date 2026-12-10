package library

import (
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"

	"agentbus/internal/cfgfile"
	"agentbus/internal/paths"
)

// Las reglas (<biblioteca>/rules/*.md) se insertan como un bloque marcado en
// el archivo de instrucciones globales de cada cliente (CLAUDE.md, AGENTS.md,
// GEMINI.md...). Se usa un bloque y no un enlace porque esos archivos suelen
// tener contenido propio de la persona, que nunca se toca.

const rulesEnd = "<!-- <<< agentbus -->"

var rulesBlockRe = regexp.MustCompile(`(?s)\n*<!-- >>> agentbus[^\n]*-->\n.*?` + regexp.QuoteMeta(rulesEnd) + `\n?`)

// Rules lista las reglas de la biblioteca.
func Rules() []string { return mdNames(filepath.Join(paths.Library(), "rules")) }

// Commands lista los comandos /slash de la biblioteca.
func Commands() []string { return mdNames(filepath.Join(paths.Library(), "commands")) }

func mdNames(dir string) []string {
	var out []string
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".md") && !strings.HasPrefix(e.Name(), ".") && !strings.EqualFold(e.Name(), "README.md") {
			out = append(out, strings.TrimSuffix(e.Name(), ".md"))
		}
	}
	sort.Strings(out)
	return out
}

// rulesContent concatena las reglas (sin su frontmatter).
func rulesContent() string {
	var parts []string
	for _, name := range Rules() {
		data, err := os.ReadFile(filepath.Join(paths.Library(), "rules", name+".md"))
		if err != nil {
			continue
		}
		if body := strings.TrimSpace(ParseAgent(string(data)).Body); body != "" {
			parts = append(parts, body)
		}
	}
	return strings.Join(parts, "\n\n")
}

// setRulesBlock pone, actualiza o quita (content == "") el bloque de reglas.
// Si al quitarlo el archivo queda vacío, se borra.
func setRulesBlock(path, content string) (bool, error) {
	data, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return false, err
	}
	text := strings.ReplaceAll(string(data), "\r\n", "\n")
	stripped := text
	if rulesBlockRe.MatchString(text) {
		stripped = strings.TrimRight(rulesBlockRe.ReplaceAllString(text, "\n"), "\n")
		if stripped != "" {
			stripped += "\n"
		}
	}
	out := stripped
	if content != "" {
		if out != "" {
			out += "\n"
		}
		src := filepath.Join(paths.Library(), "rules")
		out += "<!-- >>> agentbus: reglas de " + filepath.ToSlash(src) + " (edítalas allí: este bloque se regenera) -->\n" +
			content + "\n" + rulesEnd + "\n"
	}
	if out == string(data) {
		return false, nil
	}
	if strings.TrimSpace(out) == "" {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return false, err
		}
		return true, nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return false, err
	}
	if runtime.GOOS == "windows" && strings.Contains(string(data), "\r\n") {
		out = strings.ReplaceAll(out, "\n", "\r\n")
	}
	return true, cfgfile.WriteAtomic(path, []byte(out), 0o644)
}

// unwrapRulesBlock deja el contenido del bloque como texto normal (sin marcas).
func unwrapRulesBlock(path string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	re := regexp.MustCompile(`<!-- >>> agentbus[^\n]*-->\n|` + regexp.QuoteMeta(rulesEnd) + `\n?`)
	return cfgfile.WriteAtomic(path, re.ReplaceAll(data, nil), 0o644)
}

// ensureScriptsExecutable marca como ejecutables los scripts de la biblioteca
// (Linux/macOS), para que se puedan lanzar por nombre desde el PATH.
func ensureScriptsExecutable() {
	if runtime.GOOS == "windows" {
		return
	}
	entries, _ := os.ReadDir(filepath.Join(paths.Library(), "scripts"))
	for _, e := range entries {
		if e.IsDir() || strings.HasPrefix(e.Name(), ".") || strings.EqualFold(e.Name(), "README.md") {
			continue
		}
		p := filepath.Join(paths.Library(), "scripts", e.Name())
		if st, err := os.Stat(p); err == nil && st.Mode().Perm()&0o100 == 0 {
			_ = os.Chmod(p, st.Mode().Perm()|0o111)
		}
	}
}

const libraryReadme = `# Biblioteca de IA

Todo lo que pongas aquí queda disponible en todos tus clientes de IA (Claude Code,
Codex, Cursor, Antigravity...), en cualquier proyecto. Lo gestiona agentbus:
después de cambiar algo ejecuta ` + "`agentbus library sync`" + ` (o simplemente abre un cliente).

| Carpeta      | Contenido                                   | Cómo llega a cada cliente |
|--------------|---------------------------------------------|---------------------------|
| skills/      | <nombre>/SKILL.md (+ scripts y material)    | enlace en la carpeta de skills de cada cliente |
| agents/      | <nombre>.md (subagentes, frontmatter name/description/tools) | enlace (Claude, Cursor) o agent.json generado (Antigravity) |
| commands/    | <nombre>.md (comandos /nombre)              | enlace (Claude, Cursor, Codex prompts, Antigravity workflows) |
| rules/       | *.md (instrucciones globales)               | bloque dentro de CLAUDE.md, AGENTS.md (Codex) y GEMINI.md (Antigravity) |
| scripts/     | ejecutables                                 | se añaden al PATH de tu terminal |
| mcp/         | <nombre>.json (servidores MCP)              | se registran en la configuración de usuario de cada cliente |
| clients/     | <id>.json (definiciones de clientes de IA)  | los lee agentbus |

La skill skills/agentbus la gestiona agentbus y se sobrescribe al actualizar.

Ejemplo de servidor MCP (mcp/azure-devops.json). Fija la versión para que todo el
equipo use la misma; los tokens nunca van aquí: usa ${secret:NOMBRE} y que cada
persona lo guarde con agentbus secrets set NOMBRE.

    {
      "description": "Azure DevOps (oficial de Microsoft). Usa tu sesión de az login.",
      "command": "npx",
      "args": ["-y", "@azure-devops/mcp@2.11.1", "mi-organizacion", "-a", "azcli",
               "-d", "core", "work", "work-items", "repositories", "pipelines", "wiki"],
      "requires": ["node", "az"]
    }
`
