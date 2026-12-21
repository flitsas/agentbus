package library

import (
	"errors"
	"fmt"
	"os"

	"agentbus/internal/clients"
	"agentbus/internal/paths"
)

// linker crea y mantiene los enlaces de una fuente (la biblioteca o la carpeta
// .flitai de un proyecto) en los clientes, a partir del manifiesto anterior.
type linker struct {
	manifest map[string]Link
	want     map[string]bool
	next     []Link
	r        *Report
	conflict func(c clients.Client, target string) string
}

func newLinker(old []Link, r *Report, conflict func(clients.Client, string) string) *linker {
	k := &linker{manifest: map[string]Link{}, want: map[string]bool{}, r: r, conflict: conflict}
	for _, l := range old {
		k.manifest[l.Target] = l
	}
	return k
}

// add expone source en target. kind "link" enlaza (o copia en Windows sin
// enlaces simbólicos); "generated" lo escribe gen. Nunca sobrescribe algo que
// no creó agentbus: lo reporta como conflicto.
func (k *linker) add(c clients.Client, target, source, kind string, isDir, relative bool, gen func() error) {
	if k.want[target] { // dos clientes comparten carpeta (p. ej. Antigravity CLI e IDE)
		return
	}
	k.want[target] = true
	// El mismo elemento cambió de sitio en la fuente (p. ej. a una subcarpeta):
	// se quita lo que pusimos desde la ruta anterior y se vuelve a crear.
	if prev, ok := k.manifest[target]; ok && !samePath(prev.Source, source) && isOurs(target, prev.Source, k.manifest) {
		if err := removeOurs(prev); err != nil && !errors.Is(err, os.ErrNotExist) {
			k.r.Errors = append(k.r.Errors, err)
			k.next = append(k.next, prev)
			return
		}
	}
	if prev, ok := k.manifest[target]; ok && isOurs(target, source, k.manifest) {
		if prev.Kind == "copy" || prev.Kind == "generated" {
			// Refrescar contenido por si cambió en la fuente.
			var err error
			if prev.Kind == "generated" {
				err = gen()
			} else {
				err = copyFile(source, target)
			}
			if err != nil {
				k.r.Errors = append(k.r.Errors, err)
			}
		}
		k.next = append(k.next, prev)
		return
	}
	if paths.Exists(target) {
		if isOurs(target, source, k.manifest) { // enlace correcto creado a mano
			k.next = append(k.next, Link{Client: c.ID, Target: target, Source: source, Kind: "symlink"})
			return
		}
		// Copia idéntica (p. ej. la que dejó `uninstall`): se reemplaza por el enlace.
		if identical(target, source, kind, gen) {
			_ = os.RemoveAll(target)
		}
	}
	if paths.Exists(target) {
		k.r.Conflicts = append(k.r.Conflicts, k.conflict(c, target))
		return
	}
	var err error
	if kind == "generated" {
		err = gen()
	} else {
		kind, err = makeLink(target, source, isDir, relative)
	}
	if err != nil {
		k.r.Errors = append(k.r.Errors, fmt.Errorf("%s: %s: %w", c.ID, target, err))
		return
	}
	l := Link{Client: c.ID, Target: target, Source: source, Kind: kind}
	k.next = append(k.next, l)
	k.r.Created = append(k.r.Created, l)
}

// prune quita lo que ya no corresponde (ya no está en la fuente o su cliente
// se desinstaló) y devuelve el manifiesto nuevo.
func (k *linker) prune(old []Link) []Link {
	for _, l := range old {
		if k.want[l.Target] {
			continue
		}
		if isOurs(l.Target, l.Source, k.manifest) || !paths.Exists(l.Target) {
			if err := removeOurs(l); err != nil && !errors.Is(err, os.ErrNotExist) {
				k.r.Errors = append(k.r.Errors, err)
				k.next = append(k.next, l)
				continue
			}
			k.r.Removed = append(k.r.Removed, l)
		}
	}
	return k.next
}
