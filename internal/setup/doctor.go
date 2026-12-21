package setup

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"agentbus/internal/bus"
	"agentbus/internal/clients"
	"agentbus/internal/library"
	"agentbus/internal/mcplib"
	"agentbus/internal/paths"
)

// Doctor revisa la instalación global. Devuelve el número de problemas.
// No ejecuta los clientes (algunos, como los IDE, abrirían una ventana).
func Doctor(version string) int {
	problems := 0
	ok := func(cond bool, label, fix string) {
		if cond {
			fmt.Printf("  ✓ %s\n", label)
			return
		}
		problems++
		fmt.Printf("  ✗ %s\n      → %s\n", label, fix)
	}
	info := func(format string, a ...any) { fmt.Printf("  · "+format+"\n", a...) }

	fmt.Printf("agentbus %s — %s/%s\n", version, runtime.GOOS, runtime.GOARCH)
	bin := Exe()
	info("binario: %s", bin)
	if p, err := exec.LookPath("agentbus"); err == nil {
		r, _ := filepath.EvalSymlinks(p)
		ok(r == bin || p == bin, "agentbus en el PATH apunta a este binario", "hay otra copia en "+p+": bórrala o reinstala")
	} else {
		ok(false, "agentbus está en el PATH", "añade "+filepath.Dir(bin)+" al PATH (el instalador lo hace)")
	}
	switch {
	case !updatePossible():
		info("actualización automática: no disponible en esta compilación (sin versión o sin repositorio)")
	default:
		last := LastUpdate()
		if last == "" {
			last = "todavía no se ha comprobado"
		}
		off, byEnv := updateOff()
		switch {
		case off && byEnv:
			info("actualización automática: desactivada (AGENTBUS_NO_AUTOUPDATE); se comprueba cada %s y se avisa si hay una nueva — %s", updateCheckInterval(), last)
		case off:
			info("actualización automática: desactivada (config); se comprueba cada %s y se avisa si hay una nueva — %s (se cambia con `agentbus autoupdate`)", updateCheckInterval(), last)
		default:
			info("actualización automática: cada %s desde %s (se cambia con `agentbus autoupdate`) — %s", updateCheckInterval(), UpdateRepo(), last)
		}
	}
	b, err := bus.Open()
	ok(err == nil, "bus accesible en "+paths.Home(), fmt.Sprint(err))

	all, errs := clients.Load()
	fmt.Println("\nClientes:")
	for _, e := range errs {
		ok(false, "definición inválida", e.Error())
	}
	for _, c := range all {
		if !c.Installed() {
			info("%-22s no instalado", c.Name)
			continue
		}
		mcp, hooks := Configured(c)
		var parts []string
		if p, found := c.Binary(); found {
			parts = append(parts, p)
		}
		label := fmt.Sprintf("%-22s %s", c.Name, strings.Join(parts, " "))
		switch {
		case c.MCP != nil && !mcp:
			ok(false, label, "falta el MCP: ejecuta `agentbus install`")
		case len(c.Hooks) > 0 && !hooks:
			ok(false, label, "faltan los hooks: ejecuta `agentbus install`")
		default:
			mode := c.Delivery
			switch {
			case len(c.Hooks) == 0 && c.Wrap:
				mode += " (sin hooks: solo avisos en el título)"
			case len(c.Hooks) > 0 && !c.Wrap:
				mode = "hooks, al empezar o terminar cada turno"
			}
			ok(true, label+"  [entrega: "+mode+"]", "")
		}
		if c.Source != "incluido" {
			info("  definición: %s", c.Source)
		}
	}

	fmt.Println("\nIntegración con el shell:")
	if rc := ShellInstalled(); len(rc) > 0 {
		ok(true, "cargada desde "+strings.Join(rc, ", "), "")
	} else {
		ok(false, "no instalada", "ejecuta `agentbus install` (o usa `agentbus run <cliente>`)")
	}

	fmt.Println("\nBiblioteca compartida:")
	origin := "por defecto"
	if os.Getenv("AGENTBUS_LIBRARY") != "" {
		origin = "AGENTBUS_LIBRARY"
	} else if paths.LibrarySetting(runtime.GOOS) != "" {
		origin = "config.json"
	}
	info("%s (%s%s)", paths.Library(), origin, map[bool]string{true: ", repo git", false: ""}[library.IsGit()])
	info("%d skills, %d agentes, %d enlaces en clientes", len(library.Skills()), len(library.Agents()), len(library.Status()))
	if sel, err := library.LoadSelection(); err != nil {
		ok(false, "tu selección", err.Error()+" (elige de nuevo con `agentbus library select`)")
	} else if !sel.Everything() {
		cat := library.LoadCatalog()
		active := sel.ActiveItems(cat)
		info("tu selección: %d de %d elementos activos (`agentbus library list`)", len(active), len(cat.Items))
		for _, g := range sel.Gaps(cat, active).Needs {
			info("%s necesita %s, que no tienes activo (`agentbus library add %s`)", g.Item.Name, g.Missing.Name, g.Missing.Key())
		}
		if stale := sel.Stale(cat); len(stale) > 0 {
			info("tu selección nombra algo que ya no está en la biblioteca: %s", strings.Join(stale, ", "))
		}
	}
	switch last, problem := LastLibraryUpdate(); {
	case LibraryUpdateDisabled():
		info("actualización automática: desactivada (AGENTBUS_NO_LIBRARY_UPDATE)")
	case !library.IsGit() && library.TeamRepo() != "":
		ok(false, "no es el repo del equipo ("+library.TeamRepo()+")",
			"se clona sola si la biblioteca no tiene contenido propio; si lo tiene, `agentbus library clone` la aparta y trae la del equipo")
	case !library.IsGit():
		info("actualización automática: no aplica (no es un repo git)")
	case problem:
		ok(false, "actualización automática", strings.TrimSpace(last[strings.Index(last, " "):])+" (cuando lo resuelvas: `agentbus library sync`)")
	default:
		if last == "" {
			last = "todavía no se ha comprobado"
		}
		info("actualización automática: cada %d h desde git — %s", int(LibraryInterval.Hours()), last)
	}
	r := library.Sync(all)
	for _, c := range r.Conflicts {
		info("conflicto: %s", c)
	}
	for _, e := range r.Errors {
		ok(false, "enlace", e.Error())
	}

	if wd, err := os.Getwd(); err == nil {
		if root := library.FindProject(wd); root != "" {
			fmt.Printf("\nProyecto %s (%s):\n", root, library.ProjectDir)
			pr := library.SyncProject(root, all)
			info("%d elementos enlazados en los clientes", len(library.ProjectStatus()[root]))
			for _, c := range pr.Conflicts {
				info("conflicto: %s", c)
			}
			for _, e := range pr.Errors {
				ok(false, "enlace", e.Error())
			}
		}
	}

	fmt.Println("\nServidores MCP de la biblioteca (" + mcplib.Dir() + "):")
	findings := mcplib.Diagnose(all)
	if len(findings) == 0 {
		info("ninguno: añade definiciones <nombre>.json en esa carpeta")
	}
	for _, f := range findings {
		if f.Info {
			info("%s", f.Label)
			continue
		}
		ok(f.OK, f.Label, f.Fix)
	}
	for _, c := range r.MCP.Conflicts {
		info("conflicto: %s", c)
	}
	for _, e := range r.MCP.Errors {
		ok(false, "MCP", e.Error())
	}

	if b != nil {
		fmt.Println("\nAgentes conectados:")
		agents, _ := b.Agents()
		if len(agents) == 0 {
			info("ninguno: abre un cliente (p. ej. `claude`) en cualquier terminal")
		}
		for _, a := range agents {
			info("%s (%s) estado=%s entrega=%s dir=%s", a.ID, a.Client, b.GetState(a.ID).State, a.Delivery, a.Cwd)
		}
	}
	fmt.Println()
	if problems == 0 {
		fmt.Println("Todo listo.")
	} else {
		fmt.Printf("%d problema(s).\n", problems)
	}
	return problems
}
