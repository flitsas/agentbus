// Package library mantiene una biblioteca única de skills, agentes, comandos,
// reglas, scripts y servidores MCP y la expone a todos los clientes de IA
// instalados:
//
//	<biblioteca>/
//	├── skills/<nombre>/SKILL.md   estándar Agent Skills: se ENLAZA en cada cliente
//	├── agents/<nombre>.md         agente en Markdown con frontmatter: se ENLAZA
//	│                              donde el formato es Markdown y se GENERA donde
//	│                              es otro (p. ej. agent.json de Antigravity)
//	├── commands/<nombre>.md       comandos /slash: se ENLAZAN
//	├── rules/*.md                 reglas globales: bloque marcado en CLAUDE.md, AGENTS.md...
//	├── scripts/                   se añade al PATH
//	├── mcp/<nombre>.json          servidores MCP: se REGISTRAN en cada cliente (ver mcplib)
//	└── clients/*.json             definiciones de clientes extra (ver clients)
//
// La biblioteca puede ser un repo git del equipo: `agentbus library sync`
// hace pull y vuelve a enlazar.
package library

import (
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"agentbus/internal/cfgfile"
	"agentbus/internal/clients"
	"agentbus/internal/mcplib"
	"agentbus/internal/paths"
)

//go:embed skill/SKILL.md
var builtinSkill embed.FS

const managedMarker = ".agentbus-managed"

// Link es un elemento expuesto en un cliente.
type Link struct {
	Client string `json:"client"`
	Target string `json:"target"` // ruta dentro del cliente
	Source string `json:"source"` // ruta en la biblioteca
	Kind   string `json:"kind"`   // symlink | junction | copy | generated
}

type Report struct {
	Created   []Link
	Removed   []Link
	Conflicts []string
	Errors    []error
	MCP       mcplib.Report // servidores MCP de <biblioteca>/mcp
}

func manifestPath() string { return filepath.Join(paths.Home(), "links.json") }

func loadManifest() []Link {
	var ls []Link
	data, err := os.ReadFile(manifestPath())
	if err == nil {
		_ = json.Unmarshal(data, &ls)
	}
	return ls
}

func saveManifest(ls []Link) error {
	sort.Slice(ls, func(i, j int) bool { return ls[i].Target < ls[j].Target })
	data, _ := json.MarshalIndent(ls, "", "  ")
	if err := os.MkdirAll(paths.Home(), 0o700); err != nil {
		return err
	}
	return cfgfile.WriteAtomic(manifestPath(), data, 0o600)
}

// Ensure crea la biblioteca y actualiza la skill "agentbus" que la acompaña.
func Ensure() error {
	lib := paths.Library()
	for _, d := range []string{"skills", "agents", "commands", "rules", "scripts", "mcp", "clients"} {
		if err := os.MkdirAll(filepath.Join(lib, d), 0o755); err != nil {
			return err
		}
	}
	if readme := filepath.Join(lib, "README.md"); !paths.Exists(readme) {
		_ = os.WriteFile(readme, []byte(libraryReadme), 0o644)
	}
	ensureScriptsExecutable()
	if err := os.MkdirAll(filepath.Join(paths.Home(), "clients"), 0o755); err != nil {
		return err
	}
	dir := filepath.Join(lib, "skills", "agentbus")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	data, _ := builtinSkill.ReadFile("skill/SKILL.md")
	if err := cfgfile.WriteAtomic(filepath.Join(dir, "SKILL.md"), data, 0o644); err != nil {
		return err
	}
	return cfgfile.WriteAtomic(filepath.Join(dir, managedMarker), []byte("gestionada por agentbus: se sobrescribe al actualizar\n"), 0o644)
}

// Skills lista las skills de la biblioteca (directorios con SKILL.md).
func Skills() []string {
	var out []string
	entries, _ := os.ReadDir(filepath.Join(paths.Library(), "skills"))
	for _, e := range entries {
		if e.IsDir() && !strings.HasPrefix(e.Name(), ".") && paths.Exists(filepath.Join(paths.Library(), "skills", e.Name(), "SKILL.md")) {
			out = append(out, e.Name())
		}
	}
	return out
}

// Agents lista los agentes de la biblioteca (archivos .md).
func Agents() []string {
	var out []string
	entries, _ := os.ReadDir(filepath.Join(paths.Library(), "agents"))
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".md") && !strings.HasPrefix(e.Name(), ".") {
			out = append(out, strings.TrimSuffix(e.Name(), ".md"))
		}
	}
	return out
}

// isOurs comprueba si target es un enlace/copia nuestra hacia source.
func isOurs(target, source string, manifest map[string]Link) bool {
	if l, ok := manifest[target]; ok && l.Source == source {
		if l.Kind == "copy" || l.Kind == "generated" || l.Kind == "block" {
			return true
		}
	}
	dest, err := os.Readlink(target)
	if err != nil {
		return false
	}
	if !filepath.IsAbs(dest) {
		dest = filepath.Join(filepath.Dir(target), dest)
	}
	return samePath(dest, source)
}

func samePath(a, b string) bool {
	a, b = filepath.Clean(a), filepath.Clean(b)
	if runtime.GOOS == "windows" {
		a = strings.TrimPrefix(a, `\\?\`)
		b = strings.TrimPrefix(b, `\\?\`)
		return strings.EqualFold(a, b)
	}
	return a == b
}

// makeLink crea target → source. En Windows, si los enlaces simbólicos no están
// permitidos (sin modo desarrollador), usa junctions para directorios y copia
// para archivos.
func makeLink(target, source string, isDir bool) (string, error) {
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return "", err
	}
	err := os.Symlink(source, target)
	if err == nil {
		return "symlink", nil
	}
	if runtime.GOOS != "windows" {
		return "", err
	}
	if isDir {
		out, jerr := exec.Command("cmd", "/c", "mklink", "/J", target, source).CombinedOutput()
		if jerr == nil {
			return "junction", nil
		}
		return "", fmt.Errorf("%v / junction: %s", err, strings.TrimSpace(string(out)))
	}
	if cerr := copyFile(source, target); cerr != nil {
		return "", cerr
	}
	return "copy", nil
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

func copyDir(src, dst string) error {
	return filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		t := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(t, 0o755)
		}
		if d.Type()&fs.ModeSymlink != 0 {
			return nil
		}
		return copyFile(p, t)
	})
}

// identical compara el contenido de target con lo que agentbus pondría ahí.
func identical(target, source, kind string, gen func() error) bool {
	if kind == "generated" {
		tmp, err := os.MkdirTemp("", "agentbus-cmp-")
		if err != nil {
			return false
		}
		defer os.RemoveAll(tmp)
		data, err := os.ReadFile(filepath.Join(target, "agent.json"))
		if err != nil {
			return false
		}
		if err := writeAntigravity(source, tmp); err != nil {
			return false
		}
		want, _ := os.ReadFile(filepath.Join(tmp, "agent.json"))
		return string(data) == string(want)
	}
	return sameTree(target, source)
}

// sameTree: mismos archivos con el mismo contenido (ignora el marcador).
func sameTree(a, b string) bool {
	sa, err1 := os.Lstat(a)
	sb, err2 := os.Stat(b)
	if err1 != nil || err2 != nil || sa.Mode()&fs.ModeSymlink != 0 || sa.IsDir() != sb.IsDir() {
		return false
	}
	if !sa.IsDir() {
		x, e1 := os.ReadFile(a)
		y, e2 := os.ReadFile(b)
		return e1 == nil && e2 == nil && string(x) == string(y)
	}
	list := func(root string) map[string]string {
		m := map[string]string{}
		_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || d.Name() == managedMarker {
				return nil
			}
			rel, _ := filepath.Rel(root, p)
			data, _ := os.ReadFile(p)
			m[filepath.ToSlash(rel)] = string(data)
			return nil
		})
		return m
	}
	la, lb := list(a), list(b)
	if len(la) != len(lb) {
		return false
	}
	for k, v := range la {
		if lb[k] != v {
			return false
		}
	}
	return true
}

// removeOurs borra un elemento creado por nosotros sin tocar la biblioteca.
func removeOurs(l Link) error {
	switch l.Kind {
	case "block":
		_, err := setRulesBlock(l.Target, "")
		return err
	case "generated":
		return os.RemoveAll(l.Target)
	case "copy":
		return os.Remove(l.Target)
	default: // symlink, junction: borrar el enlace, nunca su contenido
		return os.Remove(l.Target)
	}
}

// Sync expone la biblioteca en todos los clientes instalados: crea lo que
// falte, actualiza las copias/generados y quita los que ya no existen en la
// biblioteca. Nunca sobrescribe archivos que no creó (los reporta como conflicto).
func Sync(cls []clients.Client) Report {
	var r Report
	if err := Ensure(); err != nil {
		r.Errors = append(r.Errors, err)
		return r
	}
	old := loadManifest()
	manifest := map[string]Link{}
	for _, l := range old {
		manifest[l.Target] = l
	}
	want := map[string]bool{}
	var next []Link
	lib := paths.Library()

	add := func(c clients.Client, target, source, kind string, isDir bool, gen func() error) {
		if want[target] { // dos clientes comparten carpeta (p. ej. Antigravity CLI e IDE)
			return
		}
		want[target] = true
		if prev, ok := manifest[target]; ok && isOurs(target, source, manifest) {
			if prev.Kind == "copy" || prev.Kind == "generated" {
				// Refrescar contenido por si cambió en la biblioteca.
				var err error
				if prev.Kind == "generated" {
					err = gen()
				} else {
					err = copyFile(source, target)
				}
				if err != nil {
					r.Errors = append(r.Errors, err)
				}
			}
			next = append(next, prev)
			return
		}
		if paths.Exists(target) {
			if isOurs(target, source, manifest) { // enlace correcto creado a mano
				next = append(next, Link{Client: c.ID, Target: target, Source: source, Kind: "symlink"})
				return
			}
			// Copia idéntica (p. ej. la que dejó `uninstall`): se reemplaza por el enlace.
			if identical(target, source, kind, gen) {
				_ = os.RemoveAll(target)
			}
		}
		if paths.Exists(target) {
			r.Conflicts = append(r.Conflicts, fmt.Sprintf("%s: ya existe %s (no es de agentbus; usa `agentbus library import %s` para pasarlo a la biblioteca)", c.ID, target, c.ID))
			return
		}
		var err error
		if kind == "generated" {
			err = gen()
		} else {
			kind, err = makeLink(target, source, isDir)
		}
		if err != nil {
			r.Errors = append(r.Errors, fmt.Errorf("%s: %s: %w", c.ID, target, err))
			return
		}
		l := Link{Client: c.ID, Target: target, Source: source, Kind: kind}
		next = append(next, l)
		r.Created = append(r.Created, l)
	}

	for _, c := range cls {
		if !c.Installed() {
			continue
		}
		for _, sd := range c.Skills {
			dir := paths.Expand(sd)
			for _, name := range Skills() {
				add(c, filepath.Join(dir, name), filepath.Join(lib, "skills", name), "link", true, nil)
			}
		}
		for _, sd := range c.Slash {
			dir := paths.Expand(sd)
			for _, name := range Commands() {
				add(c, filepath.Join(dir, name+".md"), filepath.Join(lib, "commands", name+".md"), "link", false, nil)
			}
		}
		if content := rulesContent(); content != "" {
			for _, rt := range c.Rules {
				target := paths.Expand(rt.Path)
				if want[target] {
					continue
				}
				want[target] = true
				_, existed := manifest[target]
				changed, err := setRulesBlock(target, content)
				if err != nil {
					r.Errors = append(r.Errors, fmt.Errorf("%s: %s: %w", c.ID, target, err))
					continue
				}
				l := Link{Client: c.ID, Target: target, Source: filepath.Join(lib, "rules"), Kind: "block"}
				next = append(next, l)
				if changed && !existed {
					r.Created = append(r.Created, l)
				}
			}
		}
		for _, at := range c.Agents {
			dir := paths.Expand(at.Dir)
			for _, name := range Agents() {
				src := filepath.Join(lib, "agents", name+".md")
				switch at.Format {
				case "markdown":
					add(c, filepath.Join(dir, name+".md"), src, "link", false, nil)
				case "antigravity":
					target := filepath.Join(dir, name)
					add(c, target, src, "generated", true, func() error { return writeAntigravity(src, target) })
				}
			}
		}
	}

	// Quitar lo que ya no está en la biblioteca (o cuyo cliente se desinstaló).
	for _, l := range old {
		if want[l.Target] {
			continue
		}
		if isOurs(l.Target, l.Source, manifest) || !paths.Exists(l.Target) {
			if err := removeOurs(l); err != nil && !errors.Is(err, os.ErrNotExist) {
				r.Errors = append(r.Errors, err)
				next = append(next, l)
				continue
			}
			r.Removed = append(r.Removed, l)
		}
	}
	if err := saveManifest(next); err != nil {
		r.Errors = append(r.Errors, err)
	}
	r.MCP = mcplib.Sync(cls, paths.Exe())
	return r
}

// Unlink quita lo que agentbus expuso en los clientes. Con materialize, cada
// enlace se sustituye por una copia real, para que el cliente conserve sus
// skills y agentes tras desinstalar (salvo la skill propia de agentbus).
func Unlink(materialize bool) Report {
	var r Report
	manifest := map[string]Link{}
	old := loadManifest()
	for _, l := range old {
		manifest[l.Target] = l
	}
	own := filepath.Join(paths.Library(), "skills", "agentbus")
	var keep []Link
	for _, l := range old {
		if !paths.Exists(l.Target) || !isOurs(l.Target, l.Source, manifest) {
			continue
		}
		var err error
		switch {
		case samePath(l.Source, own) || !materialize:
			err = removeOurs(l)
		case l.Kind == "block":
			err = unwrapRulesBlock(l.Target)
		case l.Kind == "generated":
			err = os.Remove(filepath.Join(l.Target, managedMarker))
		case l.Kind == "copy":
			// ya es una copia real
		default:
			if err = os.Remove(l.Target); err == nil {
				if st, serr := os.Stat(l.Source); serr == nil && st.IsDir() {
					err = copyDir(l.Source, l.Target)
				} else {
					err = copyFile(l.Source, l.Target)
				}
			}
		}
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			r.Errors = append(r.Errors, fmt.Errorf("%s: %w", l.Target, err))
			keep = append(keep, l)
			continue
		}
		r.Removed = append(r.Removed, l)
	}
	_ = saveManifest(keep)
	return r
}

// Status devuelve lo que está expuesto actualmente.
func Status() []Link { return loadManifest() }

// Import mueve a la biblioteca las skills y agentes propios de un cliente
// (los originales quedan en ~/.agentbus/backup/<fecha>/) y luego enlaza.
func Import(c clients.Client, all []clients.Client) ([]string, Report, error) {
	if err := Ensure(); err != nil {
		return nil, Report{}, err
	}
	lib := paths.Library()
	backup := filepath.Join(paths.Home(), "backup", time.Now().Format("20060102-150405"), c.ID)
	var imported []string
	manifest := map[string]Link{}
	for _, l := range loadManifest() {
		manifest[l.Target] = l
	}

	moveAside := func(p string) error {
		rel := strings.TrimPrefix(filepath.Clean(p), filepath.VolumeName(p))
		dst := filepath.Join(backup, rel)
		if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
			return err
		}
		if err := os.Rename(p, dst); err != nil {
			// Otro volumen: copiar y borrar.
			if err := copyDir(p, dst); err != nil {
				return err
			}
			return os.RemoveAll(p)
		}
		return nil
	}

	for _, sd := range c.Skills {
		dir := paths.Expand(sd)
		entries, _ := os.ReadDir(dir)
		for _, e := range entries {
			p := filepath.Join(dir, e.Name())
			if strings.HasPrefix(e.Name(), ".") || e.Type()&fs.ModeSymlink != 0 || !e.IsDir() {
				continue
			}
			if _, ok := manifest[p]; ok || !paths.Exists(filepath.Join(p, "SKILL.md")) {
				continue
			}
			dst := filepath.Join(lib, "skills", e.Name())
			if paths.Exists(dst) {
				imported = append(imported, fmt.Sprintf("skill %s: ya existe en la biblioteca, se deja como está en %s", e.Name(), c.ID))
				continue
			}
			if err := copyDir(p, dst); err != nil {
				return imported, Report{}, err
			}
			if err := moveAside(p); err != nil {
				return imported, Report{}, err
			}
			imported = append(imported, "skill "+e.Name())
		}
	}
	for _, at := range c.Agents {
		dir := paths.Expand(at.Dir)
		entries, _ := os.ReadDir(dir)
		for _, e := range entries {
			p := filepath.Join(dir, e.Name())
			if strings.HasPrefix(e.Name(), ".") || e.Type()&fs.ModeSymlink != 0 {
				continue
			}
			if _, ok := manifest[p]; ok {
				continue
			}
			var name, md string
			switch {
			case at.Format == "markdown" && strings.HasSuffix(e.Name(), ".md") && !e.IsDir():
				name = strings.TrimSuffix(e.Name(), ".md")
				data, err := os.ReadFile(p)
				if err != nil {
					return imported, Report{}, err
				}
				md = string(data)
			case at.Format == "antigravity" && e.IsDir() && paths.Exists(filepath.Join(p, "agent.json")):
				name = e.Name()
				var err error
				if md, err = antigravityToMarkdown(filepath.Join(p, "agent.json")); err != nil {
					return imported, Report{}, err
				}
			default:
				continue
			}
			dst := filepath.Join(lib, "agents", name+".md")
			if paths.Exists(dst) {
				imported = append(imported, fmt.Sprintf("agente %s: ya existe en la biblioteca, se deja como está en %s", name, c.ID))
				continue
			}
			if err := os.WriteFile(dst, []byte(md), 0o644); err != nil {
				return imported, Report{}, err
			}
			if err := moveAside(p); err != nil {
				return imported, Report{}, err
			}
			imported = append(imported, "agente "+name)
		}
	}
	return imported, Sync(all), nil
}

// IsGit indica si la biblioteca es un repositorio git.
func IsGit() bool { return paths.Exists(filepath.Join(paths.Library(), ".git")) }

// Clone convierte la biblioteca en un clon del repo del equipo. Si ya hay una
// biblioteca local con contenido propio, se aparta a library.local-<fecha>.
func Clone(url string) (string, error) {
	lib := paths.Library()
	moved := ""
	if paths.Exists(lib) {
		if IsGit() {
			return "", fmt.Errorf("la biblioteca ya es un repo git (%s); usa `agentbus library sync`", lib)
		}
		moved = lib + ".local-" + time.Now().Format("20060102-150405")
		if err := os.Rename(lib, moved); err != nil {
			return "", err
		}
	}
	cmd := exec.Command("git", "clone", url, lib)
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	if err := cmd.Run(); err != nil {
		if moved != "" {
			_ = os.Rename(moved, lib)
		}
		return "", err
	}
	return moved, nil
}

// Pull actualiza la biblioteca si es un repo git.
func Pull() error {
	if !IsGit() {
		return nil
	}
	cmd := exec.Command("git", "-C", paths.Library(), "pull", "--ff-only", "--quiet")
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	return cmd.Run()
}

// Relocate cambia dónde está la biblioteca en este sistema operativo: quita los
// enlaces actuales, mueve el contenido (si el destino no existe o está vacío),
// guarda la ruta en ~/.agentbus/config.json y vuelve a enlazar. Si el destino
// ya tiene contenido, se usa tal cual y la biblioteca anterior no se toca.
// value se guarda tal como lo escribe la persona (p. ej. "~/ai-library").
// key es la entrada de config.json donde se guarda: el sistema actual o "default".
func Relocate(value, key string, all []clients.Client) (moved bool, old string, r Report, err error) {
	old = paths.Library()
	dst := paths.Expand(value)
	if !filepath.IsAbs(dst) {
		if dst, err = filepath.Abs(dst); err != nil {
			return
		}
		value = dst
	}
	if samePath(old, dst) {
		err = paths.SetLibrarySetting(key, value)
		r = Sync(all)
		return
	}
	if rel, rerr := filepath.Rel(old, dst); rerr == nil && !strings.HasPrefix(rel, "..") {
		err = fmt.Errorf("la nueva ruta no puede estar dentro de la biblioteca actual (%s)", old)
		return
	}
	if ur := Unlink(false); len(ur.Errors) > 0 {
		err = fmt.Errorf("no se pudieron quitar los enlaces actuales: %v", ur.Errors[0])
		return
	}
	if paths.Exists(old) && emptyOrMissing(dst) {
		_ = os.Remove(dst) // si existe, está vacío
		if err = os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return
		}
		if rerr := os.Rename(old, dst); rerr != nil {
			// Otro disco o volumen: copiar y borrar.
			if err = copyDir(old, dst); err != nil {
				return
			}
			if err = os.RemoveAll(old); err != nil {
				return
			}
		}
		moved = true
	}
	if err = paths.SetLibrarySetting(key, value); err != nil {
		return
	}
	r = Sync(all)
	return
}

func emptyOrMissing(dir string) bool {
	entries, err := os.ReadDir(dir)
	return err != nil || len(entries) == 0
}
