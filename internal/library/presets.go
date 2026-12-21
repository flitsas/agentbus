package library

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"agentbus/internal/paths"
)

const presetsFile = "presets.json"

// Preset es una preselección: todo lo que hace falta para un tipo de trabajo.
// Las define el equipo en presets.json, en la raíz de la biblioteca, y se
// muestran en ese orden:
//
//	[{"name": "diseno", "title": "Diseño", "description": "Marca, piezas y maquetas, sin código",
//	  "categories": ["diseno"], "include": ["agent:anna"], "exclude": ["agent:caleb"]}]
type Preset struct {
	Name        string `json:"name"`
	Title       string `json:"title"`
	Description string `json:"description"`
	Selection
}

// Label es el nombre para las personas.
func (p Preset) Label() string {
	if p.Title != "" {
		return p.Title
	}
	return p.Name
}

func loadPresets(root string) ([]Preset, error) {
	file := filepath.Join(root, presetsFile)
	data, err := os.ReadFile(file)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var list []Preset
	if err := json.Unmarshal(bytes.TrimPrefix(data, []byte("\xef\xbb\xbf")), &list); err != nil {
		return nil, fmt.Errorf("%s no es válido: %w", file, err)
	}
	for i := range list {
		if strings.TrimSpace(list[i].Name) == "" {
			return nil, fmt.Errorf("%s: a la preselección %d le falta \"name\"", file, i+1)
		}
		list[i].Presets = nil // una preselección no contiene otras
	}
	return list, nil
}

func findPreset(list []Preset, name string) (Preset, bool) {
	for _, p := range list {
		if fold(p.Name) == fold(name) {
			return p, true
		}
	}
	return Preset{}, false
}

// Preset busca una preselección por nombre.
func (c Catalog) Preset(name string) (Preset, bool) { return findPreset(c.Presets, name) }

func (c Catalog) presetNames() string {
	var out []string
	for _, p := range c.Presets {
		out = append(out, p.Name)
	}
	if len(out) == 0 {
		return "ninguna"
	}
	return strings.Join(out, ", ")
}

// linkPresets enlaza los nombres guardados con lo que define la biblioteca. Si
// alguno no está (se borró o presets.json no se puede leer), no se desactiva
// nada: quitarle a alguien sus agentes por un error ajeno sería peor.
func (s *Selection) linkPresets(root string) error {
	if len(s.Presets) == 0 {
		return nil
	}
	list, err := loadPresets(root)
	var missing []string
	for _, name := range s.Presets {
		if p, ok := findPreset(list, name); ok {
			s.presets = append(s.presets, p)
		} else {
			missing = append(missing, name)
		}
	}
	if len(missing) == 0 {
		return nil
	}
	s.unresolved = true
	if err == nil {
		err = errors.New("no está en la biblioteca")
	}
	return fmt.Errorf("%s: no se puede usar la preselección %s, así que se enlaza todo: %w", paths.ConfigPath(), strings.Join(missing, ", "), err)
}

// AddPreset activa una preselección, también lo que el equipo le añada después.
func (s *Selection) AddPreset(c Catalog, p Preset) {
	for _, it := range c.Items {
		if p.Active(it) {
			s.Exclude = dropKey(s.Exclude, it)
		}
	}
	if s.All || s.HasPreset(p) {
		return
	}
	s.Presets = append(slices.Clone(s.Presets), p.Name)
	s.presets = append(slices.Clone(s.presets), p)
}

// RemovePreset quita una preselección. Lo elegido por otra vía se mantiene.
func (s *Selection) RemovePreset(name string) {
	s.Presets = slices.DeleteFunc(slices.Clone(s.Presets), func(x string) bool { return fold(x) == fold(name) })
	s.presets = slices.DeleteFunc(slices.Clone(s.presets), func(p Preset) bool { return fold(p.Name) == fold(name) })
	s.unresolved = len(s.presets) < len(s.Presets)
}

// InPreset indica si un elemento está activo por una preselección. Lo que ahí
// falta del flujo lo decidió el equipo, así que no hay que avisarlo.
func (s Selection) InPreset(it Item) bool {
	return slices.ContainsFunc(s.presets, func(p Preset) bool { return p.Active(it) })
}

// HasPreset indica si una preselección está elegida.
func (s Selection) HasPreset(p Preset) bool {
	_, ok := findPreset(s.presets, p.Name)
	return ok
}

// PresetLabels son los nombres de las preselecciones elegidas.
func (s Selection) PresetLabels() string {
	var out []string
	for _, p := range s.presets {
		out = append(out, p.Label())
	}
	return strings.Join(out, " + ")
}

// IsPreset indica que la selección es justo esa preselección, sin cambios.
func (s Selection) IsPreset(p Preset) bool {
	return !s.All && len(s.Presets) == 1 && fold(s.Presets[0]) == fold(p.Name) &&
		len(s.Categories)+len(s.Include)+len(s.Exclude) == 0
}
