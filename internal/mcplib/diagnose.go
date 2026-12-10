package mcplib

import (
	"fmt"
	"sort"
	"strings"

	"agentbus/internal/clients"
	"agentbus/internal/mcpcfg"
	"agentbus/internal/secrets"
)

// Finding es una línea del diagnóstico de `agentbus doctor`.
type Finding struct {
	OK    bool // false = problema que impide usar el servidor
	Info  bool // aviso informativo, no cuenta como problema
	Label string
	Fix   string
}

// Diagnose revisa cada servidor de la biblioteca: programas, variables y
// secretos que necesita, en qué clientes está, y duplicados configurados a mano.
func Diagnose(cls []clients.Client) []Finding {
	var out []Finding
	defs, _, errs := Load()
	for _, e := range errs {
		out = append(out, Finding{Label: "definición inválida", Fix: e.Error()})
	}
	registered := map[string][]string{}
	for _, m := range Status() {
		registered[m.Name] = append(registered[m.Name], m.Client)
	}
	for _, d := range defs {
		if d.Disabled {
			out = append(out, Finding{Info: true, Label: d.Name + ": desactivado"})
			continue
		}
		kind := "local"
		if d.URL != "" {
			kind = "remoto"
		}
		where := registered[d.Name]
		sort.Strings(where)
		label := fmt.Sprintf("%s (%s) en: %s", d.Name, kind, strings.Join(where, ", "))
		if len(where) == 0 {
			label = fmt.Sprintf("%s (%s): aún no registrado en ningún cliente", d.Name, kind)
		}
		var problems []string
		if d.URL == "" {
			cmd := d.Command
			if !strings.Contains(cmd, "${") {
				if _, _, err := LookCommand(cmd); err != nil {
					problems = append(problems, fmt.Sprintf("no encuentro %q: instálalo o añádelo al PATH", cmd))
				}
			}
		}
		for _, req := range d.Requires {
			if _, _, err := LookCommand(req); err != nil {
				problems = append(problems, fmt.Sprintf("necesita %q y no está instalado", req))
			}
		}
		envs, secs := d.Refs()
		for _, s := range secs {
			if !secrets.Has(s) {
				problems = append(problems, fmt.Sprintf("falta el secreto %s: `agentbus secrets set %s`", s, s))
			}
		}
		for _, e := range envs {
			if _, err := expand("${env:" + e + "}"); err != nil {
				problems = append(problems, fmt.Sprintf("falta la variable de entorno %s", e))
			}
		}
		out = append(out, Finding{OK: len(problems) == 0, Label: label, Fix: strings.Join(problems, "; ")})
		out = append(out, duplicates(cls, d)...)
	}
	return out
}

// duplicates avisa de servidores configurados a mano que lanzan lo mismo con
// otro nombre (el modelo vería las herramientas dos veces) y de los que un
// proyecto define con el mismo nombre (tienen prioridad sobre el global).
func duplicates(cls []clients.Client, d Def) []Finding {
	var out []Finding
	pkg := mcpcfg.PackageOf(mcpcfg.Server{Command: d.Command, Args: d.Args, URL: d.URL})
	seen := map[string]bool{}
	for _, c := range cls {
		if c.MCP == nil || !c.Installed() {
			continue
		}
		t := mcpcfg.Target(c.MCP, c.ID)
		if seen[t] {
			continue
		}
		seen[t] = true
		all, err := mcpcfg.List(c.MCP)
		if err != nil {
			continue
		}
		for name, s := range all {
			if name != d.Name && name != "agentbus" && mcpcfg.PackageOf(s) == pkg {
				out = append(out, Finding{Info: true, Label: fmt.Sprintf("  %s también tiene %q configurado a mano con el mismo paquete (%s): bórralo para no duplicar herramientas", c.ID, name, mcpcfg.Where(c.MCP))})
			}
		}
		projects, err := mcpcfg.ListProjects(c.MCP)
		if err != nil {
			continue
		}
		var dirs []string
		for dir, servers := range projects {
			for name, s := range servers {
				if name == d.Name || mcpcfg.PackageOf(s) == pkg {
					dirs = append(dirs, dir+" ("+name+")")
				}
			}
		}
		sort.Strings(dirs)
		if len(dirs) > 0 {
			out = append(out, Finding{Info: true, Label: fmt.Sprintf("  %s: %d proyecto(s) tienen su propia configuración, que tiene prioridad o duplica la global: %s", c.ID, len(dirs), strings.Join(dirs, ", "))})
		}
	}
	return out
}
