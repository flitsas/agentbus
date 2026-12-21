package library

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"agentbus/internal/paths"
)

// Selection es lo que cada persona elige usar de la biblioteca. Se guarda en
// "roster" de ~/.agentbus/config.json, nunca en el repo del equipo:
//
//	{"roster": {"presets": ["desarrollo"], "include": ["agent:jason"], "exclude": ["agent:albert"]}}
//
// Está activo lo que pertenece a alguna de las preselecciones o categorías (o
// todo, con "all") más include, menos exclude. Sin "roster", todo está activo.
type Selection struct {
	All        bool     `json:"all,omitempty"`
	Presets    []string `json:"presets,omitempty"`
	Categories []string `json:"categories,omitempty"`
	Include    []string `json:"include,omitempty"`
	Exclude    []string `json:"exclude,omitempty"`

	presets    []Preset // Presets, tal como los define la biblioteca
	unresolved bool     // alguno no se encontró: cuenta como "todo"
}

const rosterKey = "roster"

// LoadSelection lee la selección. Si no hay, o no se entiende, es "todo".
func LoadSelection() (Selection, error) {
	raw := paths.ConfigGet(rosterKey)
	if raw == nil {
		return Selection{All: true}, nil
	}
	data, _ := json.Marshal(raw)
	var s Selection
	if err := json.Unmarshal(data, &s); err != nil {
		return Selection{All: true}, fmt.Errorf("%s: %q no es válido y se ignora, así que se enlaza todo: %w", paths.ConfigPath(), rosterKey, err)
	}
	return s, s.linkPresets(paths.Library())
}

// Save guarda la selección. "Todo, sin excepciones" es el valor por defecto y
// no deja nada en config.json.
func (s Selection) Save() error {
	if s.Everything() {
		return paths.ConfigSet(rosterKey, nil)
	}
	return paths.ConfigSet(rosterKey, s)
}

// Everything indica que no hay nada desactivado.
func (s Selection) Everything() bool { return s.All && len(s.Exclude) == 0 }

func hasKey(list []string, it Item) bool {
	return slices.ContainsFunc(list, func(ref string) bool {
		kind, name := splitRef(ref)
		return (kind == "" || kind == it.Kind) && fold(name) == fold(it.Name)
	})
}

func dropKey(list []string, it Item) []string {
	return slices.DeleteFunc(slices.Clone(list), func(ref string) bool { return hasKey([]string{ref}, it) })
}

// Active indica si un elemento está elegido.
func (s Selection) Active(it Item) bool {
	switch {
	case it.Managed():
		return true
	case hasKey(s.Exclude, it):
		return false
	case s.All || s.unresolved || hasKey(s.Include, it) || s.InPreset(it):
		return true
	}
	return slices.ContainsFunc(s.Categories, it.HasCategory)
}

// ActiveItems devuelve los elementos elegidos.
func (s Selection) ActiveItems(c Catalog) []Item {
	var out []Item
	for _, it := range c.Items {
		if s.Active(it) {
			out = append(out, it)
		}
	}
	return out
}

// AddItem activa un elemento.
func (s *Selection) AddItem(it Item) {
	s.Exclude = dropKey(s.Exclude, it)
	if !s.Active(it) {
		s.Include = append(slices.Clone(s.Include), it.Key())
	}
}

// RemoveItem desactiva un elemento.
func (s *Selection) RemoveItem(it Item) {
	s.Include = dropKey(s.Include, it)
	if s.Active(it) && !it.Managed() {
		s.Exclude = append(slices.Clone(s.Exclude), it.Key())
	}
}

// AddCategory activa una categoría entera, también lo que se le añada después.
func (s *Selection) AddCategory(c Catalog, name string) {
	if !s.All && !slices.ContainsFunc(s.Categories, func(x string) bool { return fold(x) == fold(name) }) {
		s.Categories = append(slices.Clone(s.Categories), name)
	}
	for _, it := range c.Items {
		if it.HasCategory(name) {
			s.Exclude = dropKey(s.Exclude, it)
		}
	}
}

// RemoveCategory desactiva todo lo de una categoría, aunque esté en otra. Las
// reglas compartidas con otras categorías se mantienen si alguna sigue activa:
// quitar "devops" no debe quitar los convenios de todo el equipo.
func (s *Selection) RemoveCategory(c Catalog, name string) {
	s.Categories = slices.DeleteFunc(slices.Clone(s.Categories), func(x string) bool { return fold(x) == fold(name) })
	for _, it := range c.Items {
		if it.HasCategory(name) && !(it.Kind == KindRule && len(it.Categories) > 1) {
			s.RemoveItem(it)
		}
	}
}

// Target es lo que la persona nombra al elegir: una preselección, una categoría
// o un elemento.
type Target struct {
	Preset   string
	Category string
	Item     Item
}

// Resolve interpreta lo que escribe la persona: el nombre de una categoría o
// de un elemento, o "category:x", "agent:x", "skill:x"... si hay dudas. Las
// preselecciones siempre van como "preset:x": suelen llamarse como una categoría.
func (c Catalog) Resolve(text string) (Target, error) {
	text = strings.TrimSpace(text)
	if k, n, ok := strings.Cut(text, ":"); ok && fold(k) == "preset" {
		if p, ok := c.Preset(n); ok {
			return Target{Preset: p.Name}, nil
		}
		return Target{}, fmt.Errorf("no existe la preselección %q (hay: %s)", strings.TrimSpace(n), c.presetNames())
	}
	if k, n, ok := strings.Cut(text, ":"); ok && (fold(k) == "category" || fold(k) == "categoria") {
		if cat, ok := c.category(n); ok {
			return Target{Category: cat}, nil
		}
		return Target{}, fmt.Errorf("no existe la categoría %q (hay: %s)", strings.TrimSpace(n), strings.Join(c.Categories(), ", "))
	}
	items := c.Find(text)
	cat, isCat := c.category(text)
	if isCat && len(items) == 0 {
		return Target{Category: cat}, nil
	}
	if !isCat && len(items) == 1 {
		return Target{Item: items[0]}, nil
	}
	if !isCat && len(items) == 0 {
		return Target{}, fmt.Errorf("%q no es un elemento ni una categoría de la biblioteca (mira `agentbus library list`)", text)
	}
	var options []string
	if isCat {
		options = append(options, "category:"+cat)
	}
	for _, it := range items {
		options = append(options, it.Key())
	}
	return Target{}, fmt.Errorf("%q es ambiguo: usa %s", text, strings.Join(options, " o "))
}

// Add y Remove aplican lo que nombró la persona.
func (s *Selection) Add(c Catalog, t Target) {
	if p, ok := c.Preset(t.Preset); ok && t.Preset != "" {
		s.AddPreset(c, p)
	} else if t.Category != "" {
		s.AddCategory(c, t.Category)
	} else {
		s.AddItem(t.Item)
	}
}

func (s *Selection) Remove(c Catalog, t Target) {
	if t.Preset != "" {
		s.RemovePreset(t.Preset)
	} else if t.Category != "" {
		s.RemoveCategory(c, t.Category)
	} else {
		s.RemoveItem(t.Item)
	}
}

// Stale devuelve lo elegido que ya no existe en la biblioteca.
func (s Selection) Stale(c Catalog) []string {
	var out []string
	for _, x := range s.Presets {
		if _, ok := c.Preset(x); !ok {
			out = append(out, "preset:"+x)
		}
	}
	for _, x := range s.Categories {
		if _, ok := c.category(x); !ok {
			out = append(out, "category:"+x)
		}
	}
	for _, x := range append(slices.Clone(s.Include), s.Exclude...) {
		if len(c.Find(x)) == 0 {
			out = append(out, x)
		}
	}
	return out
}

// Gap es una relación entre un elemento activo y otro que no lo está.
type Gap struct {
	Item    Item
	Missing Item
}

// Gaps son los huecos de lo elegido. Ninguno impide guardar.
type Gaps struct {
	Needs []Gap // imprescindible para el propio rol
	Next  []Gap // el siguiente del flujo no está
	From  []Gap // quien le entrega el trabajo no está
}

// Empty indica que no falta nada.
func (g Gaps) Empty() bool { return len(g.Needs)+len(g.Next)+len(g.From) == 0 }

// Gaps calcula los huecos de unos elementos con la selección actual.
func (s Selection) Gaps(c Catalog, items []Item) Gaps {
	var g Gaps
	for _, it := range items {
		d := c.Deps(it)
		pick := func(list []Item) []Gap {
			var out []Gap
			for _, x := range list {
				if !s.Active(x) {
					out = append(out, Gap{Item: it, Missing: x})
				}
			}
			return out
		}
		g.Needs = append(g.Needs, pick(d.Needs)...)
		g.Next = append(g.Next, pick(d.Next)...)
		g.From = append(g.From, pick(d.From)...)
	}
	return g
}

// CompleteFlow activa el resto del flujo de unos elementos: a quién entregan,
// quién les entrega y lo imprescindible de todos ellos. Solo da un paso en cada
// sentido, para no activar el equipo entero por la cadena; repetirlo sobre lo
// añadido sigue avanzando. Devuelve lo que activó.
func (s *Selection) CompleteFlow(c Catalog, items []Item) []Item {
	var added []Item
	add := func(it Item) {
		if !s.Active(it) {
			s.AddItem(it)
			added = append(added, it)
		}
	}
	pending := slices.Clone(items)
	for _, it := range items {
		d := c.Deps(it)
		for _, x := range append(d.Next, d.From...) {
			add(x)
			pending = appendItem(pending, x)
		}
	}
	for i := 0; i < len(pending); i++ { // needs, hasta el final
		for _, x := range c.Deps(pending[i]).Needs {
			add(x)
			pending = appendItem(pending, x)
		}
	}
	return added
}

// RosterText describe lo activo y lo que no, con sus relaciones. Lo leen las
// personas (`agentbus library list`) y los agentes (herramienta bus_roster).
func RosterText(c Catalog, s Selection, keep func(Item) bool) string {
	var sb strings.Builder
	active := len(s.ActiveItems(c))
	if s.Everything() {
		fmt.Fprintf(&sb, "Todo activo: %d elementos (sin selección personal).\n", active)
	} else {
		fmt.Fprintf(&sb, "Activos %d de %d elementos", active, len(c.Items))
		if l := s.PresetLabels(); l != "" {
			fmt.Fprintf(&sb, " (preselección: %s)", l)
		}
		sb.WriteString(".\n")
	}
	for _, kind := range Kinds {
		var rows []Item
		width := 0
		for _, it := range c.OfKind(kind) {
			if keep == nil || keep(it) {
				rows = append(rows, it)
				width = max(width, len([]rune(it.Name)))
			}
		}
		if len(rows) == 0 {
			continue
		}
		fmt.Fprintf(&sb, "\n%s:\n", KindPlural(kind))
		for _, it := range rows {
			mark := "[ ]"
			if s.Active(it) {
				mark = "[x]"
			}
			var extra []string
			switch {
			case it.Managed():
				extra = append(extra, "siempre activa")
			case len(it.Categories) > 0:
				extra = append(extra, strings.Join(it.Categories, ", "))
			default:
				extra = append(extra, "sin categoría")
			}
			d := c.Deps(it)
			if len(d.Needs) > 0 {
				extra = append(extra, "necesita: "+Names(d.Needs))
			}
			if len(d.Next) > 0 {
				extra = append(extra, "entrega a: "+Names(d.Next))
			}
			fmt.Fprintf(&sb, "  %s %-*s  %s\n", mark, width, it.Name, strings.Join(extra, " · "))
		}
	}
	return sb.String()
}

// Names une los nombres de unos elementos.
func Names(items []Item) string { return strings.Join(names(items), ", ") }
