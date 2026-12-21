package library

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"agentbus/internal/paths"
)

// Tipos de elementos de la biblioteca que se pueden elegir.
const (
	KindAgent   = "agent"
	KindSkill   = "skill"
	KindCommand = "command"
	KindRule    = "rule"
)

// Kinds en el orden en que se muestran.
var Kinds = []string{KindAgent, KindSkill, KindCommand, KindRule}

// KindLabel es el nombre de un tipo para las personas.
func KindLabel(kind string) string {
	switch kind {
	case KindAgent:
		return "agente"
	case KindCommand:
		return "comando"
	case KindRule:
		return "regla"
	}
	return kind
}

// KindPlural es el nombre de un grupo de elementos.
func KindPlural(kind string) string {
	return map[string]string{KindAgent: "Agentes", KindSkill: "Skills", KindCommand: "Comandos", KindRule: "Reglas"}[kind]
}

// Item es un agente, skill, comando o regla de la biblioteca. Su identidad es
// el `name` del frontmatter (o el nombre del archivo si no lo tiene), nunca la
// ruta: en los clientes se publica siempre plano, con ese nombre, aunque en la
// biblioteca esté en una subcarpeta.
//
//	---
//	name: adiris
//	description: ...
//	category: [diseno, desarrollo]   categorías (una o varias)
//	needs: [diseno-interfaces]       imprescindible para hacer su propio trabajo
//	next: [jiwoon]                   a quién entrega: el siguiente del flujo
//	---
//
// needs y next se escriben en un solo sentido; el inverso ("le entrega", "lo
// necesita") lo calcula el catálogo.
type Item struct {
	Kind        string
	Name        string
	Path        string // archivo .md, o carpeta de la skill
	Description string
	Categories  []string
	Needs       []string
	Next        []string
}

// Key identifica un elemento en config.json: "agent:adiris".
func (i Item) Key() string { return i.Kind + ":" + i.Name }

// Managed: la skill de agentbus es parte del programa y siempre está activa.
func (i Item) Managed() bool { return i.Kind == KindSkill && i.Name == "agentbus" }

// HasCategory compara sin mayúsculas ni tildes ("diseño" = "diseno").
func (i Item) HasCategory(c string) bool {
	for _, x := range i.Categories {
		if fold(x) == fold(c) {
			return true
		}
	}
	return false
}

var folder = strings.NewReplacer("á", "a", "é", "e", "í", "i", "ó", "o", "ú", "u", "ü", "u", "ñ", "n")

func fold(s string) string { return folder.Replace(strings.ToLower(strings.TrimSpace(s))) }

// Catalog es el contenido de la biblioteca y las relaciones entre sus elementos.
type Catalog struct {
	Items      []Item
	Duplicates []string // elementos que no se publican porque otro ya usa su nombre
	Presets    []Preset // preselecciones del equipo
	PresetsErr error    // presets.json no se pudo leer
}

// LoadCatalog lee la biblioteca.
func LoadCatalog() Catalog { return loadCatalog(paths.Library()) }

// Skills y Agents son los nombres de todo lo que hay, esté elegido o no.
func Skills() []string { return names(LoadCatalog().OfKind(KindSkill)) }

func Agents() []string { return names(LoadCatalog().OfKind(KindAgent)) }

func names(items []Item) []string {
	var out []string
	for _, it := range items {
		out = append(out, it.Name)
	}
	return out
}

func loadCatalog(root string) Catalog {
	var c Catalog
	c.Presets, c.PresetsErr = loadPresets(root)
	for _, kind := range Kinds {
		var found []Item
		if kind == KindSkill {
			found = findSkills(filepath.Join(root, "skills"))
		} else {
			found = findMarkdown(filepath.Join(root, kind+"s"), kind)
		}
		// Con el mismo nombre gana el menos anidado; luego, por ruta.
		sort.Slice(found, func(i, j int) bool {
			di, dj := strings.Count(found[i].Path, string(filepath.Separator)), strings.Count(found[j].Path, string(filepath.Separator))
			if di != dj {
				return di < dj
			}
			return found[i].Path < found[j].Path
		})
		seen := map[string]Item{}
		var unique []Item
		for _, it := range found {
			// Sin distinguir mayúsculas: en macOS y Windows sería el mismo archivo.
			if prev, ok := seen[strings.ToLower(it.Name)]; ok {
				c.Duplicates = append(c.Duplicates, fmt.Sprintf("%s %s está repetido en la biblioteca: se usa %s y se ignora %s", KindLabel(kind), it.Name, prev.Path, it.Path))
				continue
			}
			seen[strings.ToLower(it.Name)] = it
			unique = append(unique, it)
		}
		sort.Slice(unique, func(i, j int) bool { return unique[i].Name < unique[j].Name })
		c.Items = append(c.Items, unique...)
	}
	return c
}

func findSkills(dir string) []Item {
	var out []Item
	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || !d.IsDir() || p == dir {
			return nil
		}
		if strings.HasPrefix(d.Name(), ".") {
			return filepath.SkipDir
		}
		file := filepath.Join(p, "SKILL.md")
		if !paths.Exists(file) {
			return nil // carpeta que agrupa skills
		}
		out = append(out, readItem(KindSkill, p, file, d.Name()))
		return filepath.SkipDir // lo de dentro es material de la skill
	})
	return out
}

func findMarkdown(dir, kind string) []Item {
	var out []Item
	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || p == dir {
			return nil
		}
		if strings.HasPrefix(d.Name(), ".") {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() || !strings.HasSuffix(d.Name(), ".md") || strings.EqualFold(d.Name(), "README.md") {
			return nil
		}
		out = append(out, readItem(kind, p, p, strings.TrimSuffix(d.Name(), ".md")))
		return nil
	})
	return out
}

// validName: se usa como nombre de archivo en los clientes.
var validName = regexp.MustCompile(`^[\p{L}\p{N}_][\p{L}\p{N} ._-]*$`)

func readItem(kind, path, file, fallback string) Item {
	it := Item{Kind: kind, Name: fallback, Path: path}
	data, err := os.ReadFile(file)
	if err != nil {
		return it
	}
	m := ParseAgent(strings.TrimPrefix(string(data), "\xef\xbb\xbf")).Meta
	if n := m["name"]; validName.MatchString(n) {
		it.Name = n
	}
	it.Description = m["description"]
	it.Categories = splitList(m["category"])
	it.Needs = splitList(m["needs"])
	it.Next = splitList(m["next"])
	return it
}

// OfKind devuelve los elementos de un tipo.
func (c Catalog) OfKind(kind string) []Item {
	var out []Item
	for _, it := range c.Items {
		if it.Kind == kind {
			out = append(out, it)
		}
	}
	return out
}

// Categories devuelve las categorías que existen, ordenadas.
func (c Catalog) Categories() []string {
	seen := map[string]bool{}
	var out []string
	for _, it := range c.Items {
		for _, x := range it.Categories {
			if !seen[fold(x)] {
				seen[fold(x)] = true
				out = append(out, x)
			}
		}
	}
	sort.Strings(out)
	return out
}

// category devuelve una categoría tal como está escrita en la biblioteca.
func (c Catalog) category(name string) (string, bool) {
	for _, x := range c.Categories() {
		if fold(x) == fold(name) {
			return x, true
		}
	}
	return "", false
}

// Find busca por nombre, con el tipo delante si hace falta ("skill:x").
func (c Catalog) Find(ref string) []Item {
	kind, name := splitRef(ref)
	var out []Item
	for _, it := range c.Items {
		if (kind == "" || it.Kind == kind) && fold(it.Name) == fold(name) {
			out = append(out, it)
		}
	}
	return out
}

// splitRef separa "agent:x" o "agente:x". Sin un tipo conocido, todo es nombre.
func splitRef(ref string) (kind, name string) {
	if k, n, ok := strings.Cut(ref, ":"); ok {
		k = fold(k)
		for _, kind := range Kinds {
			if k == kind || k == KindLabel(kind) {
				return kind, strings.TrimSpace(n)
			}
		}
	}
	return "", strings.TrimSpace(ref)
}

// Deps son las relaciones de un elemento, en los dos sentidos.
type Deps struct {
	Needs    []Item   // lo que necesita
	NeededBy []Item   // quién lo necesita
	Next     []Item   // a quién entrega
	From     []Item   // quién le entrega
	Missing  []string // referencias a algo que no está en la biblioteca
}

// Deps calcula las relaciones de un elemento.
func (c Catalog) Deps(it Item) Deps {
	var d Deps
	resolve := func(refs []string) []Item {
		var out []Item
		for _, r := range refs {
			found := c.Find(r)
			if len(found) == 0 {
				d.Missing = append(d.Missing, r)
			}
			for _, f := range found {
				if f.Key() != it.Key() {
					out = appendItem(out, f)
				}
			}
		}
		return out
	}
	d.Needs, d.Next = resolve(it.Needs), resolve(it.Next)
	for _, other := range c.Items {
		if other.Key() == it.Key() {
			continue
		}
		if c.refers(other.Needs, it) {
			d.NeededBy = append(d.NeededBy, other)
		}
		if c.refers(other.Next, it) {
			d.From = append(d.From, other)
		}
	}
	return d
}

func (c Catalog) refers(refs []string, it Item) bool {
	for _, r := range refs {
		for _, f := range c.Find(r) {
			if f.Key() == it.Key() {
				return true
			}
		}
	}
	return false
}

func appendItem(list []Item, it Item) []Item {
	for _, x := range list {
		if x.Key() == it.Key() {
			return list
		}
	}
	return append(list, it)
}
