package library

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"agentbus/internal/cfgfile"
	"agentbus/internal/clients"
	"agentbus/internal/paths"
)

// ProjectDir es la carpeta de un repo con sus skills, agentes, comandos y
// reglas propios, en un formato único para todos los clientes:
//
//	<proyecto>/.flitai/
//	├── skills/<nombre>/SKILL.md
//	├── agents/<nombre>.md
//	├── commands/<nombre>.md
//	└── rules/<nombre>.md
//
// Viaja con el repo del proyecto. agentbus la enlaza en las carpetas de
// proyecto de cada cliente (.claude/, .cursor/...), y esos enlaces se apuntan
// en .git/info/exclude: no aparecen en `git status` ni se suben.
const ProjectDir = ".flitai"

var projectSubdirs = []string{"skills", "agents", "commands", "rules"}

// FindProject devuelve la raíz del proyecto que contiene dir: el primer
// directorio, subiendo desde dir, que tenga una carpeta .flitai. No sube hasta
// la carpeta personal (ahí, en macOS y Windows, ~/.flitai sería la biblioteca).
func FindProject(dir string) string {
	if dir == "" {
		return ""
	}
	dir, err := filepath.Abs(dir)
	if err != nil {
		return ""
	}
	home, _ := os.UserHomeDir()
	lib := paths.Library()
	for {
		if home != "" && samePath(dir, home) {
			return ""
		}
		cand := filepath.Join(dir, ProjectDir)
		if st, err := os.Stat(cand); err == nil && st.IsDir() && !samePath(cand, lib) {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		dir = parent
	}
}

func projectsManifestPath() string { return filepath.Join(paths.Home(), "projects.json") }

func loadProjects() map[string][]Link {
	m := map[string][]Link{}
	if data, err := os.ReadFile(projectsManifestPath()); err == nil {
		_ = json.Unmarshal(data, &m)
	}
	return m
}

func saveProjects(m map[string][]Link) error {
	for k, ls := range m {
		if len(ls) == 0 {
			delete(m, k)
			continue
		}
		sort.Slice(ls, func(i, j int) bool { return ls[i].Target < ls[j].Target })
	}
	data, _ := json.MarshalIndent(m, "", "  ")
	if err := os.MkdirAll(paths.Home(), 0o700); err != nil {
		return err
	}
	return cfgfile.WriteAtomic(projectsManifestPath(), data, 0o600)
}

// projectPath valida una ruta de la definición del cliente: relativa y sin "..".
func projectPath(root, rel string) (string, bool) {
	if rel == "" || filepath.IsAbs(rel) || filepath.VolumeName(rel) != "" || strings.HasPrefix(rel, "/") || strings.HasPrefix(rel, `\`) ||
		strings.HasPrefix(rel, "~") || strings.Contains(rel, "..") {
		return "", false
	}
	return filepath.Join(root, filepath.FromSlash(rel)), true
}

// SyncProjectAt sincroniza el proyecto que contiene dir, si lo hay. Pensado
// para llamarse al abrir un cliente: si no hay .flitai, solo cuesta unos stat.
func SyncProjectAt(dir string, cls []clients.Client) (string, Report) {
	root := FindProject(dir)
	if root == "" {
		return "", Report{}
	}
	return root, SyncProject(root, cls)
}

// SyncProject enlaza <root>/.flitai en las carpetas de proyecto de los clientes
// instalados, quita lo que ya no está y mantiene .git/info/exclude al día.
// Nunca sobrescribe archivos del proyecto: los reporta como conflicto.
func SyncProject(root string, cls []clients.Client) Report {
	var r Report
	root, _ = filepath.Abs(root)
	src := filepath.Join(root, ProjectDir)
	all := loadProjects()
	old := all[root]
	k := newLinker(old, &r, func(c clients.Client, target string) string {
		rel, _ := filepath.Rel(root, target)
		return fmt.Sprintf("%s: ya existe %s en el proyecto (no es de agentbus): renómbralo o muévelo a %s", c.ID, rel, ProjectDir)
	})
	if paths.Exists(src) {
		for _, c := range cls {
			if c.Project == nil || !c.Installed() {
				continue
			}
			linkProject(k, c, root, src)
		}
	}
	next := k.prune(old)
	all[root] = next
	if err := saveProjects(all); err != nil {
		r.Errors = append(r.Errors, err)
	}
	if len(r.Created) > 0 || len(r.Removed) > 0 || !excludeUpToDate(root, next) {
		if err := setGitExclude(root, next); err != nil {
			r.Errors = append(r.Errors, err)
		}
	}
	return r
}

func linkProject(k *linker, c clients.Client, root, src string) {
	p := c.Project
	for _, d := range p.Skills {
		dir, ok := projectPath(root, d)
		if !ok {
			continue
		}
		for _, name := range skillsIn(src) {
			k.add(c, filepath.Join(dir, name), filepath.Join(src, "skills", name), "link", true, true, nil)
		}
	}
	for _, d := range p.Slash {
		dir, ok := projectPath(root, d)
		if !ok {
			continue
		}
		for _, name := range mdNames(filepath.Join(src, "commands")) {
			k.add(c, filepath.Join(dir, name+".md"), filepath.Join(src, "commands", name+".md"), "link", false, true, nil)
		}
	}
	for _, at := range p.Agents {
		dir, ok := projectPath(root, at.Dir)
		if !ok {
			continue
		}
		for _, name := range agentsIn(src) {
			source := filepath.Join(src, "agents", name+".md")
			switch at.Format {
			case "markdown":
				k.add(c, filepath.Join(dir, name+".md"), source, "link", false, true, nil)
			case "antigravity":
				target := filepath.Join(dir, name)
				k.add(c, target, source, "generated", true, true, func() error { return writeAntigravity(source, target) })
			case "antigravity-md":
				target := filepath.Join(dir, name+".md")
				k.add(c, target, source, "generated", false, true, func() error { return writeAntigravityMD(source, target) })
			}
		}
	}
	for _, rd := range p.Rules {
		dir, ok := projectPath(root, rd.Dir)
		if !ok {
			continue
		}
		ext := ".md"
		if rd.Format == "cursor" {
			ext = ".mdc"
		}
		format := rd.Format
		for _, name := range mdNames(filepath.Join(src, "rules")) {
			// Las reglas se generan (no se enlazan): cada cliente quiere su
			// frontmatter, y Claude Code trata un enlace a otra carpeta como una
			// importación externa que hay que aprobar.
			source := filepath.Join(src, "rules", name+".md")
			target := filepath.Join(dir, name+ext)
			k.add(c, target, source, "generated", false, true, func() error { return writeRule(format, source, target) })
		}
	}
}

// UnlinkProjects quita de todos los proyectos los enlaces que creó agentbus
// (sus originales siguen en cada .flitai).
func UnlinkProjects() Report {
	var r Report
	all := loadProjects()
	for root, ls := range all {
		k := newLinker(ls, &r, nil)
		all[root] = k.prune(ls)
		if err := setGitExclude(root, all[root]); err != nil && !os.IsNotExist(err) {
			r.Errors = append(r.Errors, err)
		}
	}
	if err := saveProjects(all); err != nil {
		r.Errors = append(r.Errors, err)
	}
	return r
}

// ProjectStatus devuelve los enlaces de cada proyecto.
func ProjectStatus() map[string][]Link { return loadProjects() }

// InitProject crea la carpeta .flitai con su estructura y un README.
func InitProject(root string) (string, error) {
	src := filepath.Join(root, ProjectDir)
	for _, d := range projectSubdirs {
		if err := os.MkdirAll(filepath.Join(src, d), 0o755); err != nil {
			return "", err
		}
		keep := filepath.Join(src, d, ".gitkeep")
		if !paths.Exists(keep) {
			_ = os.WriteFile(keep, nil, 0o644)
		}
	}
	readme := filepath.Join(src, "README.md")
	if !paths.Exists(readme) {
		if err := os.WriteFile(readme, []byte(projectReadme), 0o644); err != nil {
			return "", err
		}
	}
	return src, nil
}

// --- .git/info/exclude -------------------------------------------------------

const (
	excludeBegin = "# >>> agentbus: enlaces de .flitai (se regeneran solos) >>>"
	excludeEnd   = "# <<< agentbus <<<"
)

// gitDirs devuelve la raíz del repo que contiene dir y su archivo
// info/exclude (también en worktrees, donde .git es un archivo).
func gitDirs(dir string) (top, exclude string) {
	for d := dir; ; {
		g := filepath.Join(d, ".git")
		if st, err := os.Stat(g); err == nil {
			if st.IsDir() {
				return d, filepath.Join(g, "info", "exclude")
			}
			data, err := os.ReadFile(g)
			if err != nil {
				return "", ""
			}
			gd := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(string(data)), "gitdir:"))
			if !filepath.IsAbs(gd) {
				gd = filepath.Join(d, gd)
			}
			if c, err := os.ReadFile(filepath.Join(gd, "commondir")); err == nil {
				cd := strings.TrimSpace(string(c))
				if !filepath.IsAbs(cd) {
					cd = filepath.Join(gd, cd)
				}
				gd = cd
			}
			return d, filepath.Join(gd, "info", "exclude")
		}
		parent := filepath.Dir(d)
		if parent == d {
			return "", ""
		}
		d = parent
	}
}

func excludeLines(root string, links []Link) (string, []string) {
	top, file := gitDirs(root)
	if top == "" {
		return "", nil
	}
	var lines []string
	for _, l := range links {
		if rel, err := filepath.Rel(top, l.Target); err == nil && !strings.HasPrefix(rel, "..") {
			lines = append(lines, "/"+filepath.ToSlash(rel))
		}
	}
	sort.Strings(lines)
	return file, lines
}

func excludeBlock(lines []string) string {
	if len(lines) == 0 {
		return ""
	}
	return excludeBegin + "\n" + strings.Join(lines, "\n") + "\n" + excludeEnd + "\n"
}

// splitExclude separa el archivo en lo de la persona y nuestro bloque.
func splitExclude(text string) (rest, block string) {
	i := strings.Index(text, excludeBegin)
	if i < 0 {
		return text, ""
	}
	j := strings.Index(text[i:], excludeEnd)
	if j < 0 {
		return text, ""
	}
	end := i + j + len(excludeEnd)
	if end < len(text) && text[end] == '\n' {
		end++
	}
	return text[:i] + text[end:], text[i:end]
}

func excludeUpToDate(root string, links []Link) bool {
	file, lines := excludeLines(root, links)
	if file == "" {
		return true
	}
	data, _ := os.ReadFile(file)
	_, block := splitExclude(string(data))
	return block == excludeBlock(lines)
}

func setGitExclude(root string, links []Link) error {
	file, lines := excludeLines(root, links)
	if file == "" {
		return nil
	}
	data, err := os.ReadFile(file)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	rest, block := splitExclude(string(data))
	want := excludeBlock(lines)
	if block == want {
		return nil
	}
	if want != "" && rest != "" && !strings.HasSuffix(rest, "\n") {
		rest += "\n"
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		return err
	}
	return cfgfile.WriteAtomic(file, []byte(rest+want), 0o644)
}

const projectReadme = `# .flitai: agentes, skills, comandos y reglas de este proyecto

Lo que pongas aquí lo usan todos los clientes de IA (Claude Code, Codex,
Cursor, Antigravity...) cuando trabajan en este repo. Se escribe una sola vez,
en un formato común, y agentbus lo enlaza en las carpetas de cada cliente
(.claude/, .cursor/...) al abrirlo. Esos enlaces no se suben: agentbus los
apunta en .git/info/exclude.

| Carpeta   | Contenido |
|-----------|-----------|
| skills/   | <nombre>/SKILL.md (+ scripts y material) |
| agents/   | <nombre>.md: subagentes con frontmatter name, description y tools |
| commands/ | <nombre>.md: comandos /nombre |
| rules/    | <nombre>.md: reglas del proyecto, siempre activas |

Lo que sirve en cualquier proyecto va en la biblioteca del equipo, no aquí.
Las instrucciones generales del repo siguen en AGENTS.md / CLAUDE.md.
Después de cambiar algo: ` + "`agentbus project sync`" + ` (o vuelve a abrir el cliente).
`
