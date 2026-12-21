package main

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"

	"agentbus/internal/clients"
	"agentbus/internal/library"

	"golang.org/x/term"
)

const rosterUsage = `uso:
  agentbus library list [<categoría>] [--active]
  agentbus library deps <nombre>
  agentbus library select [<categoría o nombre>...] [--except <x>,<y>] [--flow]
  agentbus library select --all
  agentbus library add <categoría o nombre>... [--flow]
  agentbus library remove <categoría o nombre>...
  agentbus library flow [<nombre>...]`

// cmdRoster: qué usa cada persona de la biblioteca. Se guarda en
// ~/.agentbus/config.json, no en el repo del equipo.
func cmdRoster(sub string, args []string, all []clients.Client) {
	if err := library.Ensure(); err != nil {
		die("%v", err)
	}
	var words, except []string
	flags := map[string]bool{}
	for i := 0; i < len(args); i++ {
		switch a := args[i]; {
		case a == "--except" && i+1 < len(args):
			i++
			except = append(except, strings.Split(args[i], ",")...)
		case strings.HasPrefix(a, "--except="):
			except = append(except, strings.Split(strings.TrimPrefix(a, "--except="), ",")...)
		case (a == "--flow" && (sub == "select" || sub == "add")) || (a == "--all" && sub == "select") || (a == "--active" && sub == "list"):
			flags[a] = true
		case strings.HasPrefix(a, "-"):
			die("opción desconocida %q\n%s", a, rosterUsage)
		default:
			words = append(words, a)
		}
	}
	if len(except) > 0 && sub != "select" {
		die("--except solo vale con `library select`")
	}
	cat := library.LoadCatalog()
	before, err := library.LoadSelection()
	if err != nil {
		fmt.Fprintln(os.Stderr, "  ! "+err.Error())
	}
	sel := before
	targets := resolveAll(cat, words)

	switch sub {
	case "list":
		if len(targets) > 1 || (len(targets) == 1 && targets[0].Category == "") {
			die("indica una sola categoría (hay: %s)", strings.Join(cat.Categories(), ", "))
		}
		fmt.Print(library.RosterText(cat, sel, func(it library.Item) bool {
			return (len(targets) == 0 || it.HasCategory(targets[0].Category)) && (!flags["--active"] || sel.Active(it))
		}))
		fmt.Printf("\nCategorías: %s\n", strings.Join(cat.Categories(), ", "))
		printStale(os.Stdout, cat, sel)
		return
	case "deps":
		if len(targets) != 1 || targets[0].Category != "" {
			die("uso: agentbus library deps <nombre>")
		}
		printDeps(os.Stdout, cat, sel, targets[0].Item)
		return
	case "select":
		switch {
		case flags["--all"]:
			if len(words) > 0 {
				die("--all activa todo: no lleva nombres (para quitar algo, --except)")
			}
			sel = library.Selection{All: true}
		case len(words) == 0 && len(except) == 0:
			if !term.IsTerminal(int(os.Stdin.Fd())) {
				die("indica qué quieres usar\n%s", rosterUsage)
			}
			var ok bool
			if sel, ok = selectMenu(os.Stdin, os.Stdout, cat, before); !ok {
				fmt.Println("Sin cambios.")
				return
			}
		default:
			// Solo --except: todo menos eso.
			sel = library.Selection{All: len(words) == 0}
		}
		for _, t := range targets {
			sel.Add(cat, t)
		}
		for _, t := range resolveAll(cat, except) {
			sel.Remove(cat, t)
		}
	case "add":
		if len(targets) == 0 {
			die("%s", rosterUsage)
		}
		for _, t := range targets {
			sel.Add(cat, t)
		}
	case "remove", "rm":
		if len(targets) == 0 {
			die("%s", rosterUsage)
		}
		for _, t := range targets {
			if t.Item.Managed() {
				die("la skill agentbus es parte del programa y siempre está activa")
			}
			sel.Remove(cat, t)
		}
	case "flow":
		for _, t := range targets {
			if t.Category != "" {
				die("`library flow` completa el flujo de elementos, no de categorías: %s", t.Category)
			}
			sel.Add(cat, t)
		}
	}
	if sub == "flow" || flags["--flow"] {
		sel.CompleteFlow(cat, flowSeeds(cat, sel, targets))
	}

	if err := sel.Save(); err != nil {
		die("no se pudo guardar la selección: %v", err)
	}
	r := library.Sync(all)
	printChanges(os.Stdout, cat, before, sel)
	if sub != "remove" && sub != "rm" {
		for _, t := range targets {
			if t.Category == "" {
				fmt.Println()
				printDeps(os.Stdout, cat, sel, t.Item)
			}
		}
	}
	printGaps(os.Stdout, cat, sel)
	fmt.Printf("\n%d enlaces nuevos, %d eliminados. Lo verás en las sesiones que abras a partir de ahora.\n", len(r.Created), len(r.Removed))
	printLibraryIssues(r)
}

// flowSeeds: de qué elementos se completa el flujo. Sin nombres (o con una
// categoría), de todo lo activo.
func flowSeeds(cat library.Catalog, sel library.Selection, targets []library.Target) []library.Item {
	var out []library.Item
	for _, t := range targets {
		if t.Category != "" {
			return sel.ActiveItems(cat)
		}
		out = append(out, t.Item)
	}
	if len(out) == 0 {
		return sel.ActiveItems(cat)
	}
	return out
}

func resolveAll(cat library.Catalog, words []string) []library.Target {
	var out []library.Target
	for _, w := range words {
		if strings.TrimSpace(w) == "" {
			continue
		}
		t, err := cat.Resolve(w)
		if err != nil {
			die("%v", err)
		}
		out = append(out, t)
	}
	return out
}

// printActive resume la biblioteca en `agentbus library`.
func printActive() {
	cat := library.LoadCatalog()
	sel, err := library.LoadSelection()
	if err != nil {
		fmt.Println("  ! " + err.Error())
	}
	split := func(kind string) (on, off []library.Item) {
		for _, it := range cat.OfKind(kind) {
			if sel.Active(it) {
				on = append(on, it)
			} else {
				off = append(off, it)
			}
		}
		return
	}
	for _, k := range []struct{ kind, label string }{{library.KindSkill, "Skills: "}, {library.KindAgent, "Agentes:"}} {
		on, off := split(k.kind)
		line := library.Names(on)
		if len(off) > 0 {
			line += "  (sin activar: " + library.Names(off) + ")"
		}
		fmt.Printf("%s %s\n", k.label, line)
	}
	if !sel.Everything() {
		fmt.Printf("Selección personal: %d de %d elementos (`agentbus library list` para verla, `select --all` para volver a todo)\n", len(sel.ActiveItems(cat)), len(cat.Items))
	}
}

func printStale(w io.Writer, cat library.Catalog, sel library.Selection) {
	if stale := sel.Stale(cat); len(stale) > 0 {
		fmt.Fprintf(w, "  ! Tu selección nombra algo que ya no está en la biblioteca: %s\n", strings.Join(stale, ", "))
	}
}

// printDeps muestra las relaciones de un elemento en los dos sentidos.
func printDeps(w io.Writer, cat library.Catalog, sel library.Selection, it library.Item) {
	state := "activo"
	if !sel.Active(it) {
		state = "sin activar"
	}
	fmt.Fprintf(w, "%s (%s, %s)\n", it.Name, library.KindLabel(it.Kind), state)
	d := cat.Deps(it)
	row := func(label string, items []library.Item) {
		if len(items) == 0 {
			return
		}
		var parts []string
		for _, x := range items {
			s := x.Name
			if !sel.Active(x) {
				s += " (sin activar)"
			}
			parts = append(parts, s)
		}
		fmt.Fprintf(w, "  %-15s %s\n", label, strings.Join(parts, ", "))
	}
	row("necesita:", d.Needs)
	row("lo necesitan:", d.NeededBy)
	row("entrega a:", d.Next)
	row("recibe de:", d.From)
	if len(d.Needs)+len(d.NeededBy)+len(d.Next)+len(d.From) == 0 {
		fmt.Fprintln(w, "  no depende de nada ni nada depende de él")
	}
	if len(d.Missing) > 0 {
		fmt.Fprintf(w, "  ! nombra algo que no está en la biblioteca: %s\n", strings.Join(d.Missing, ", "))
	}
}

// printGaps avisa de lo que falta para completar el flujo. Nunca impide guardar.
func printGaps(w io.Writer, cat library.Catalog, sel library.Selection) {
	active := sel.ActiveItems(cat)
	g := sel.Gaps(cat, active)
	if len(g.Needs) > 0 {
		fmt.Fprintln(w, "\n! Falta algo imprescindible:")
		for _, x := range g.Needs {
			fmt.Fprintf(w, "    %s necesita %s para hacer su trabajo → agentbus library add %s\n", x.Item.Name, x.Missing.Name, x.Missing.Key())
		}
	}
	if len(g.Next)+len(g.From) > 0 {
		fmt.Fprintln(w, "\nEl flujo está incompleto (opcional):")
		for _, x := range g.Next {
			fmt.Fprintf(w, "    %s entrega a %s (sin activar)\n", x.Item.Name, x.Missing.Name)
		}
		for _, x := range g.From {
			fmt.Fprintf(w, "    %s recibe de %s (sin activar)\n", x.Item.Name, x.Missing.Name)
		}
		fmt.Fprintln(w, "  Para añadir el resto de este flujo: agentbus library flow")
	}
	var rules []library.Item
	for _, it := range cat.OfKind(library.KindRule) {
		if !sel.Active(it) {
			rules = append(rules, it)
		}
	}
	if len(rules) > 0 {
		fmt.Fprintf(w, "\nReglas del equipo que no se aplicarán en tus clientes: %s\n", library.Names(rules))
	}
	printStale(w, cat, sel)
}

func printChanges(w io.Writer, cat library.Catalog, before, after library.Selection) {
	var on, off []library.Item
	for _, it := range cat.Items {
		switch was, is := before.Active(it), after.Active(it); {
		case is && !was:
			on = append(on, it)
		case was && !is:
			off = append(off, it)
		}
	}
	if len(on) > 0 {
		fmt.Fprintf(w, "Activado: %s\n", library.Names(on))
	}
	if len(off) > 0 {
		fmt.Fprintf(w, "Desactivado: %s\n", library.Names(off))
	}
	if len(on)+len(off) == 0 {
		fmt.Fprintln(w, "La selección no cambia nada de lo que ya tenías activo.")
	}
	fmt.Fprintf(w, "Activos: %d de %d elementos.\n", len(after.ActiveItems(cat)), len(cat.Items))
}

// selectMenu deja marcar y desmarcar uno a uno, viendo al momento de quién
// depende cada elemento. Devuelve false si la persona sale sin guardar.
func selectMenu(in io.Reader, out io.Writer, cat library.Catalog, sel library.Selection) (library.Selection, bool) {
	var items []library.Item
	for _, it := range cat.Items {
		if !it.Managed() {
			items = append(items, it)
		}
	}
	show := func() {
		kind := ""
		for i, it := range items {
			if it.Kind != kind {
				kind = it.Kind
				fmt.Fprintf(out, "\n%s\n", strings.ToUpper(library.KindLabel(kind)))
			}
			mark := "[ ]"
			if sel.Active(it) {
				mark = "[x]"
			}
			fmt.Fprintf(out, "  %2d) %s %s (%s)\n", i+1, mark, it.Name, strings.Join(it.Categories, ", "))
		}
	}
	help := func() {
		fmt.Fprintf(out, `
  número o nombre   marcar o desmarcar
  categoría         marcarla entera (%s)
  f                 añadir el resto del flujo de lo último que marcaste
  todo | nada       marcar o desmarcar todo
  l                 ver la lista        g  guardar        q  salir sin guardar
`, strings.Join(cat.Categories(), ", "))
	}
	show()
	help()
	var last []library.Item
	sc := bufio.NewScanner(in)
	for {
		fmt.Fprint(out, "\n> ")
		if !sc.Scan() {
			return sel, false
		}
		word := strings.TrimSpace(sc.Text())
		switch strings.ToLower(word) {
		case "":
			continue
		case "g":
			return sel, true
		case "q":
			return sel, false
		case "l":
			show()
			continue
		case "?", "h":
			help()
			continue
		case "todo":
			sel, last = library.Selection{All: true}, nil
			show()
			continue
		case "nada":
			sel, last = library.Selection{}, nil
			show()
			continue
		case "f":
			seeds := last
			if len(seeds) == 0 {
				seeds = sel.ActiveItems(cat)
			}
			added := sel.CompleteFlow(cat, seeds)
			if len(added) == 0 {
				fmt.Fprintln(out, "Ese flujo ya está completo.")
				continue
			}
			fmt.Fprintf(out, "Añadido: %s\n", library.Names(added))
			last = added // repetir «f» sigue avanzando
			continue
		}
		var t library.Target
		if n, err := strconv.Atoi(word); err == nil {
			if n < 1 || n > len(items) {
				fmt.Fprintf(out, "No hay ningún elemento %d.\n", n)
				continue
			}
			t.Item = items[n-1]
		} else if t, err = cat.Resolve(word); err != nil {
			fmt.Fprintln(out, err)
			continue
		}
		if t.Category != "" {
			sel.AddCategory(cat, t.Category)
			last = slices.DeleteFunc(slices.Clone(items), func(it library.Item) bool { return !it.HasCategory(t.Category) })
			fmt.Fprintf(out, "Marcado todo lo de %s: %s\n", t.Category, library.Names(last))
			continue
		}
		if t.Item.Managed() {
			fmt.Fprintln(out, "La skill agentbus siempre está activa.")
			continue
		}
		if sel.Active(t.Item) {
			sel.RemoveItem(t.Item)
			last = nil
		} else {
			sel.AddItem(t.Item)
			last = []library.Item{t.Item}
		}
		printDeps(out, cat, sel, t.Item)
		if len(last) > 0 && !sel.Gaps(cat, last).Empty() {
			fmt.Fprintln(out, "  Escribe «f» para añadir el resto de este flujo.")
		}
	}
}
