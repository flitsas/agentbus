// agentbus: bus local y global para que los clientes de IA abiertos en una
// máquina (Claude Code, Codex, Cursor, Antigravity, o cualquiera que se defina)
// se pasen mensajes y tareas con contexto, y compartan skills y agentes.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"

	"agentbus/internal/bus"
	"agentbus/internal/clients"
	"agentbus/internal/library"
	"agentbus/internal/mcplib"
	"agentbus/internal/mcpserver"
	"agentbus/internal/paths"
	"agentbus/internal/runner"
	"agentbus/internal/secrets"
	"agentbus/internal/setup"

	"golang.org/x/term"
)

// Se fijan en el build: -ldflags "-X main.version=v1.2.3 -X main.repo=org/agentbus"
var (
	version = "dev"
	repo    = ""
)

const usage = `agentbus — conecta tus clientes de IA entre sí y con una biblioteca común

Instalación y mantenimiento:
  agentbus install [--clients a,b] [--no-shell] [--library ruta]   configura todos los clientes (global)
  agentbus uninstall [--remove-library]          deshace la instalación
  agentbus doctor                                 revisa instalación, clientes y biblioteca
  agentbus update                                 actualiza al último release (también se hace solo)
  agentbus autoupdate [15m|30m|1h|3h|6h|24h|off]  cada cuánto se actualiza solo (sin argumentos: menú)
  agentbus clients                                clientes soportados y dónde se definen

Biblioteca compartida de skills, agentes, comandos, reglas, scripts y MCP:
  agentbus library                                estado
  agentbus library sync                           traer los cambios del repo y enlazar (también se hace solo)
  agentbus library import <cliente>               mover a la biblioteca las skills/agentes de un cliente
  agentbus library clone [org/repo | url-git]     usar un repo como biblioteca (por defecto, el del equipo)
  agentbus library path [ruta] [--os <so>]        ver o cambiar dónde está la biblioteca

Qué usas tú de la biblioteca (por defecto, todo; <x> es una categoría o un nombre):
  agentbus library list [<categoría>] [--active]  qué hay, qué tienes activo y sus relaciones
  agentbus library deps <nombre>                  de quién depende y quién depende de él
  agentbus library select                         menú: flechas para moverse, espacio para marcar
  agentbus library select --preset <nombre>       usar una preselección del equipo (desarrollo, diseno...)
  agentbus library select [<x>...] [--except y]   usar solo esto (--all: todo)
  agentbus library add <x>... [--flow]            activar algo más (--flow: con el resto de su flujo)
  agentbus library remove <x>...                  desactivar algo
  agentbus library flow [<nombre>...]             añadir el resto del flujo de lo que elegiste

Carpeta .flitai de un proyecto (sus propios agentes, skills, comandos y reglas):
  agentbus project                                estado del proyecto actual
  agentbus project init [dir]                     crear .flitai en la raíz del repo
  agentbus project sync [dir]                     enlazar ya (también se hace solo al abrir un cliente)

Servidores MCP globales (<biblioteca>/mcp/<nombre>.json, en todos los clientes):
  agentbus secrets set <NOMBRE>                   guardar un token en el almacén del sistema
  agentbus secrets list                           nombres guardados (nunca los valores)
  agentbus secrets rm <NOMBRE>                    borrar un secreto

Bus:
  agentbus agents                                 agentes conectados
  agentbus send <agente> <texto...>               enviar un mensaje como persona
  agentbus inbox <agente>                         pendientes de un agente (sin marcarlos)
  agentbus log <agente> [-n 10]                   mensajes ya leídos
  agentbus trace <agente>                         estados y entregas de un agente (para entender un retraso)
  agentbus clean [--days 30] [--all]              borrar mensajes viejos y agentes cerrados (también a diario)
  agentbus handoff export <id> [-o HANDOFF.md]   guardar un handoff en Markdown (para git)
  agentbus handoff import <archivo> --to <agente>

Uso interno (lo lanzan la integración de shell y los clientes):
  agentbus run [--name ID] [--delivery hooks|heuristic|notify] <cliente> [args del cliente...]
  agentbus mcp
  agentbus mcp-exec <nombre>                      lanza un servidor MCP de la biblioteca
  agentbus hook <cliente> [evento]
  agentbus watch <agente>                         vigilante que despierta a un agente pasivo en su terminal
  agentbus update --auto                          actualización en segundo plano (deja update.log)
`

func die(format string, a ...any) {
	fmt.Fprintf(os.Stderr, "agentbus: "+format+"\n", a...)
	os.Exit(1)
}

func main() {
	setup.Build.Version, setup.Build.Repo = version, repo
	if len(os.Args) < 2 {
		fmt.Print(usage)
		os.Exit(2)
	}
	cmd, args := os.Args[1], os.Args[2:]
	switch cmd {
	case "run":
		cmdRun(args)
	case "mcp":
		// Cada sesión de un cliente conectado (CLI o IDE) arranca este servidor:
		// se aprovecha para conectar clientes nuevos y sincronizar la biblioteca
		// en segundo plano, sin escribir en la salida estándar (es el canal MCP).
		synced := make(chan struct{})
		go func() {
			defer close(synced)
			setup.AutoSync(30*time.Second, 0)
			if wd, err := os.Getwd(); err == nil {
				setup.SyncProject(wd)
			}
		}()
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
		err := mcpserver.Run(ctx, version)
		stop()
		select { // no cortar una sincronización a medias
		case <-synced:
		case <-time.After(20 * time.Second):
		}
		if err != nil && ctx.Err() == nil {
			die("%v", err)
		}
	case "mcp-exec":
		if len(args) != 1 {
			die("uso: agentbus mcp-exec <nombre>")
		}
		if err := mcplib.Exec(args[0]); err != nil {
			die("%v", err)
		}
	case "secrets":
		cmdSecrets(args)
	case "hook":
		setup.Hook(args)
	case "watch":
		if len(args) == 1 {
			setup.Watch(args[0])
		}
	case "install":
		cmdInstall(args)
	case "uninstall":
		cmdUninstall(args)
	case "doctor":
		if setup.Doctor(version) > 0 {
			os.Exit(1)
		}
	case "update":
		if len(args) > 0 && args[0] == "--auto" {
			setup.AutoUpdate()
			return
		}
		if err := setup.Update(setup.UpdateRepo(), version); err != nil {
			die("%v", err)
		}
	case "autoupdate":
		cmdAutoupdate(args)
	case "clean":
		cmdClean(args)
	case "trace":
		if len(args) != 1 {
			die("uso: agentbus trace <agente>")
		}
		data, err := openBus().TraceLog(args[0])
		if err != nil {
			die("no hay registro de %s", args[0])
		}
		os.Stdout.Write(data)
	case "clients":
		cmdClients()
	case "library":
		cmdLibrary(args)
	case "project":
		cmdProject(args)
	case "agents":
		cmdAgents()
	case "send":
		cmdSend(args)
	case "inbox":
		cmdInbox(args)
	case "log":
		cmdLog(args)
	case "handoff":
		cmdHandoff(args)
	case "version", "--version", "-v":
		fmt.Println("agentbus", version)
	case "help", "--help", "-h":
		fmt.Print(usage)
	default:
		fmt.Fprintf(os.Stderr, "comando desconocido %q\n\n%s", cmd, usage)
		os.Exit(2)
	}
}

func openBus() *bus.Bus {
	b, err := bus.Open()
	if err != nil {
		die("no se pudo abrir el bus: %v", err)
	}
	return b
}

func loadClients() []clients.Client {
	all, errs := clients.Load()
	for _, e := range errs {
		fmt.Fprintf(os.Stderr, "agentbus: se ignora una definición de cliente: %v\n", e)
	}
	return all
}

// cmdRun: las opciones de agentbus van ANTES del cliente; todo lo que va
// después se pasa intacto al cliente (así la integración de shell es transparente).
func cmdRun(args []string) {
	fs := flag.NewFlagSet("run", flag.ExitOnError)
	name := fs.String("name", "", "id del agente en el bus (por defecto <cliente>-N, o $AGENTBUS_NAME)")
	delivery := fs.String("delivery", "", "hooks | heuristic | notify")
	idle := fs.Duration("idle", 0, "silencio necesario antes de entregar (p. ej. 2s)")
	fs.Parse(args)
	rest := fs.Args()
	if len(rest) == 0 {
		die("indica el cliente: agentbus run <cliente> [args...]")
	}
	code, err := runner.Run(runner.Options{Client: rest[0], Name: *name, Delivery: *delivery, Idle: *idle, Args: rest[1:]})
	if err != nil {
		die("%v", err)
	}
	os.Exit(code)
}

// cmdAutoupdate: `agentbus autoupdate [intervalo|off]`. Sin argumentos muestra
// un menú para elegir cada cuánto se comprueba e instala una versión nueva.
func cmdAutoupdate(args []string) {
	if len(args) > 1 {
		die("uso: agentbus autoupdate [15m|30m|1h|3h|6h|24h|off]")
	}
	if len(args) == 1 {
		d, off, err := setup.ParseUpdateInterval(args[0])
		if err != nil {
			die("%v", err)
		}
		applyAutoupdate(d, off)
		return
	}
	// Menú interactivo.
	cur, curOff := setup.UpdateSetting()
	fmt.Printf("Actualización automática de agentbus (ahora: %s)\n\n", describeAutoupdate(cur, curOff))
	type option struct {
		label string
		d     time.Duration
	}
	options := []option{
		{"Cada 15 minutos", 15 * time.Minute},
		{"Cada 30 minutos", 30 * time.Minute},
		{"Cada hora", time.Hour},
		{"Cada 3 horas", 3 * time.Hour},
		{"Cada 6 horas", 6 * time.Hour},
		{"Cada 24 horas", 24 * time.Hour},
	}
	for i, o := range options {
		fmt.Printf("  %d) %s\n", i+1, o.label)
	}
	fmt.Printf("  %d) No actualizar automáticamente\n", len(options)+1)
	if !term.IsTerminal(int(os.Stdin.Fd())) {
		fmt.Println("\nUso: agentbus autoupdate [15m|30m|1h|3h|6h|24h|off]")
		return
	}
	fmt.Printf("\nElige [1-%d]: ", len(options)+1)
	var choice string
	if _, err := fmt.Scanln(&choice); err != nil {
		die("opción inválida")
	}
	n, err := strconv.Atoi(strings.TrimSpace(choice))
	if err != nil || n < 1 || n > len(options)+1 {
		die("opción inválida %q", choice)
	}
	if n == len(options)+1 {
		applyAutoupdate(0, true)
		return
	}
	applyAutoupdate(options[n-1].d, false)
}

func describeAutoupdate(d time.Duration, off bool) string {
	if off {
		return "desactivada"
	}
	return "cada " + d.String()
}

func applyAutoupdate(d time.Duration, off bool) {
	if err := setup.SetUpdateSetting(d, off); err != nil {
		die("%v", err)
	}
	fmt.Printf("Actualización automática: %s.\n", describeAutoupdate(d, off))
	if !off && setup.UpdateRepo() != "" {
		fmt.Println("Para tener ya la última versión: agentbus update")
	}
	if os.Getenv("AGENTBUS_UPDATE_INTERVAL") != "" || os.Getenv("AGENTBUS_NO_AUTOUPDATE") != "" {
		fmt.Println("Ojo: las variables AGENTBUS_UPDATE_INTERVAL/AGENTBUS_NO_AUTOUPDATE están definidas en este entorno y tienen prioridad sobre lo guardado.")
	}
}

func printResult(r setup.Result, quiet bool) {
	if !quiet {
		for _, l := range r.Lines {
			fmt.Println("  ✓ " + l)
		}
	}
	for _, w := range r.Warnings {
		fmt.Println("  ! " + w)
	}
}

func cmdInstall(args []string) {
	fs := flag.NewFlagSet("install", flag.ExitOnError)
	only := fs.String("clients", "", "solo estos clientes (ids separados por comas)")
	noShell := fs.Bool("no-shell", false, "no tocar los archivos de arranque del shell")
	quiet := fs.Bool("quiet", false, "mostrar solo avisos")
	libPath := fs.String("library", "", "ubicación de la biblioteca en este sistema (p. ej. ~/ai-library)")
	fs.Parse(args)
	var ids []string
	for _, s := range strings.Split(*only, ",") {
		if s = strings.TrimSpace(s); s != "" {
			ids = append(ids, s)
		}
	}
	all := loadClients()
	bin := setup.Exe()
	if _, err := bus.Open(); err != nil {
		die("%v", err)
	}
	if !*quiet {
		fmt.Printf("Instalando agentbus (%s)\n\nClientes:\n", bin)
	}
	printResult(setup.Install(all, ids, bin), *quiet)

	if !*noShell {
		r, err := setup.InstallShell(all, bin)
		if err != nil {
			die("%v", err)
		}
		if !*quiet {
			fmt.Println("\nShell:")
		}
		printResult(r, *quiet)
	}

	if *libPath != "" {
		if _, _, _, err := library.Relocate(*libPath, runtime.GOOS, all); err != nil {
			die("biblioteca: %v", err)
		}
	}
	if !*quiet {
		fmt.Println()
	}
	adoptTeamLibrary()
	rep := library.Sync(all)
	if !*quiet {
		fmt.Printf("Biblioteca %s:\n", paths.Library())
		fmt.Printf("  ✓ %d skills y %d agentes; %d enlaces nuevos\n", len(library.Skills()), len(library.Agents()), len(rep.Created))
		printMCPChanges(rep.MCP)
	}
	printLibraryIssues(rep)
	if !*quiet {
		fmt.Println("\nListo. Abre una terminal nueva y usa tus clientes como siempre (claude, codex, agy...).")
		fmt.Println("Ya quedan conectados al bus. Comprueba el estado con `agentbus doctor`.")
	}
}

// adoptTeamLibrary clona la biblioteca del equipo si la local todavía no es un
// repo y no tiene nada propio. Solo informa: un fallo no detiene la instalación.
func adoptTeamLibrary() {
	if setup.LibraryUpdateDisabled() {
		return
	}
	repo, err := library.AdoptTeam(false)
	switch {
	case errors.Is(err, library.ErrOwnContent):
		fmt.Printf("  ! Tu biblioteca (%s) tiene contenido propio, así que no se reemplaza por la del equipo.\n", paths.Library())
		fmt.Println("    Para usar la del equipo: `agentbus library clone` (aparta la tuya a un lado).")
	case err != nil:
		fmt.Printf("  ! No se pudo traer la biblioteca del equipo: %v\n", err)
		fmt.Println("    Se reintentará sola al abrir un cliente. Revisa `gh auth status`.")
	case repo != "":
		fmt.Printf("  ✓ Biblioteca del equipo clonada desde %s\n", repo)
	}
}

func cmdUninstall(args []string) {
	fs := flag.NewFlagSet("uninstall", flag.ExitOnError)
	purge := fs.Bool("remove-library", false, "quitar también de los clientes las skills/agentes de la biblioteca (por defecto se dejan como copias)")
	fs.Parse(args)
	all := loadClients()
	fmt.Println("Desinstalando agentbus:")
	printResult(setup.Uninstall(all), false)
	printResult(setup.UninstallShell(), false)
	mr := mcplib.RemoveAll(all)
	if len(mr.Removed) > 0 {
		fmt.Printf("  ✓ %d servidores MCP de la biblioteca quitados de los clientes\n", len(mr.Removed))
	}
	for _, e := range mr.Errors {
		fmt.Println("  ! " + e.Error())
	}
	rep := library.Unlink(!*purge)
	if *purge {
		fmt.Printf("  ✓ %d elementos de la biblioteca quitados de los clientes\n", len(rep.Removed))
	} else {
		fmt.Printf("  ✓ %d enlaces convertidos en copias: tus clientes conservan sus skills y agentes\n", len(rep.Removed))
	}
	fmt.Printf("    La biblioteca sigue en %s\n", paths.Library())
	for _, e := range rep.Errors {
		fmt.Println("  ! " + e.Error())
	}
	if pr := library.UnlinkProjects(); len(pr.Removed) > 0 || len(pr.Errors) > 0 {
		fmt.Printf("  ✓ %d enlaces de carpetas .flitai quitados de los proyectos (los originales siguen en cada .flitai)\n", len(pr.Removed))
		printLibraryIssues(pr)
	}
	fmt.Println("\nPara borrarlo todo, elimina también", paths.Home(), "y el binario", setup.Exe())
}

func printLibraryIssues(r library.Report) {
	for _, c := range append(r.Conflicts, r.MCP.Conflicts...) {
		fmt.Println("  ! " + c)
	}
	for _, e := range append(r.Errors, r.MCP.Errors...) {
		fmt.Println("  ! " + e.Error())
	}
}

func printMCPChanges(r mcplib.Report) {
	for _, c := range r.Added {
		fmt.Printf("  + MCP %s en %s (%s)\n", c.Name, c.Client, c.Where)
	}
	for _, c := range r.Updated {
		fmt.Printf("  ~ MCP %s actualizado en %s\n", c.Name, c.Client)
	}
	for _, c := range r.Removed {
		fmt.Printf("  - MCP %s quitado de %s\n", c.Name, c.Client)
	}
}

// cmdSecrets: `agentbus secrets set|list|rm`. El valor nunca va en la línea de
// comandos (quedaría en el historial): se pide sin eco o se lee de stdin.
func cmdSecrets(args []string) {
	sub := "list"
	if len(args) > 0 {
		sub = args[0]
	}
	switch sub {
	case "list", "ls":
		list := secrets.List()
		if len(list) == 0 {
			fmt.Println("No hay secretos guardados. Guarda uno con `agentbus secrets set NOMBRE`.")
		}
		for _, e := range list {
			where := "almacén del sistema"
			if e.Backend == "file" {
				where = "archivo " + paths.Home() + "/secrets.json"
			}
			fmt.Printf("  %-30s %s\n", e.Name, where)
		}
	case "set":
		if len(args) != 2 {
			die("uso: agentbus secrets set NOMBRE   (el valor se pide sin mostrarlo, o se lee de la entrada estándar)")
		}
		name := args[1]
		if !secrets.ValidName(name) {
			die("nombre inválido %q (letras, números, _ . -)", name)
		}
		var value string
		if term.IsTerminal(int(os.Stdin.Fd())) {
			fmt.Fprintf(os.Stderr, "Valor de %s (no se muestra): ", name)
			b, err := term.ReadPassword(int(os.Stdin.Fd()))
			fmt.Fprintln(os.Stderr)
			if err != nil {
				die("%v", err)
			}
			value = string(b)
		} else {
			b, err := io.ReadAll(os.Stdin)
			if err != nil {
				die("%v", err)
			}
			value = strings.TrimRight(string(b), "\r\n")
		}
		if value == "" {
			die("valor vacío: no se guarda nada")
		}
		backend, err := secrets.Set(name, value)
		if err != nil {
			die("%v", err)
		}
		if backend == "keyring" {
			fmt.Printf("✓ %s guardado en el almacén de credenciales del sistema.\n", name)
		} else {
			fmt.Printf("✓ %s guardado en %s/secrets.json (solo legible por ti): no hay almacén de credenciales disponible.\n", name, paths.Home())
		}
	case "rm", "delete":
		if len(args) != 2 {
			die("uso: agentbus secrets rm NOMBRE")
		}
		if err := secrets.Delete(args[1]); err != nil {
			die("%v", err)
		}
		fmt.Printf("✓ %s borrado.\n", args[1])
	default:
		die("subcomando desconocido %q (set, list, rm)", sub)
	}
}

func cmdClients() {
	all := loadClients()
	fmt.Printf("%-12s %-26s %-10s %-9s %s\n", "ID", "NOMBRE", "INSTALADO", "ENTREGA", "DEFINICIÓN")
	for _, c := range all {
		inst := "no"
		if c.Installed() {
			inst = "sí"
		}
		del := c.Delivery
		if !c.Wrap {
			del = "pasivo"
		}
		fmt.Printf("%-12s %-26s %-10s %-9s %s\n", c.ID, c.Name, inst, del, c.Source)
	}
	fmt.Printf("\nAñade o sobrescribe clientes con archivos JSON en:\n  %s\n", strings.Join(clients.Dirs(), "\n  "))
}

func cmdLibrary(args []string) {
	sub := "status"
	if len(args) > 0 {
		sub = args[0]
	}
	all := loadClients()
	switch sub {
	case "status":
		if err := library.Ensure(); err != nil {
			die("%v", err)
		}
		kind := "local"
		if library.IsGit() {
			kind = "repo git"
		}
		fmt.Printf("Biblioteca: %s (%s)\n", paths.Library(), kind)
		if repo := library.TeamRepo(); repo != "" {
			fmt.Printf("Repo del equipo: %s\n", repo)
		}
		printActive()
		defs, _, errs := mcplib.Load()
		var names []string
		for _, d := range defs {
			n := d.Name
			if d.Disabled {
				n += " (desactivado)"
			}
			names = append(names, n)
		}
		fmt.Printf("MCP:     %s\n", strings.Join(names, ", "))
		for _, e := range errs {
			fmt.Println("  ! " + e.Error())
		}
		byClient := map[string]int{}
		for _, m := range mcplib.Status() {
			byClient[m.Client]++
		}
		for _, l := range library.Status() {
			byClient[l.Client]++
		}
		fmt.Println("Expuesta en:")
		for _, c := range all {
			if n := byClient[c.ID]; n > 0 {
				fmt.Printf("  %-22s %d elementos\n", c.Name, n)
			}
		}
	case "sync":
		if len(args) > 1 && args[1] == "--auto" {
			setup.LibraryAutoUpdate()
			return
		}
		adoptTeamLibrary()
		if err := library.Pull(); err != nil {
			die("git pull de la biblioteca: %v", err)
		}
		r := library.Sync(all)
		fmt.Printf("%d enlaces nuevos, %d eliminados\n", len(r.Created), len(r.Removed))
		for _, l := range r.Created {
			fmt.Printf("  + %s  (%s)\n", l.Target, l.Kind)
		}
		for _, l := range r.Removed {
			fmt.Printf("  - %s\n", l.Target)
		}
		printMCPChanges(r.MCP)
		printLibraryIssues(r)
	case "import":
		if len(args) < 2 {
			die("uso: agentbus library import <cliente>")
		}
		c, ok := clients.Get(args[1])
		if !ok {
			die("cliente desconocido %q (mira `agentbus clients`)", args[1])
		}
		imported, r, err := library.Import(c, all)
		if err != nil {
			die("%v", err)
		}
		if len(imported) == 0 {
			fmt.Println("No había nada propio que importar.")
		}
		for _, s := range imported {
			fmt.Println("  ✓ " + s)
		}
		fmt.Printf("Originales guardados en %s/backup. %d enlaces nuevos.\n", paths.Home(), len(r.Created))
		printLibraryIssues(r)
	case "list", "deps", "select", "add", "remove", "rm", "flow":
		cmdRoster(sub, args[1:], all)
	case "path":
		cmdLibraryPath(args[1:], all)
	case "clone":
		url := ""
		if len(args) > 1 {
			url = args[1]
		}
		moved, err := library.Clone(url)
		if err != nil {
			die("%v", err)
		}
		if moved != "" {
			fmt.Printf("Tu biblioteca anterior quedó en %s (copia lo que quieras conservar al repo).\n", moved)
		}
		r := library.Sync(all)
		fmt.Printf("Biblioteca del equipo lista: %d skills, %d agentes, %d enlaces nuevos.\n", len(library.Skills()), len(library.Agents()), len(r.Created))
		printLibraryIssues(r)
	default:
		die("subcomando desconocido %q (status, list, deps, select, add, remove, flow, sync, import, clone, path)", sub)
	}
}

// cmdProject: `agentbus project [status|init|sync] [dir]`, la carpeta .flitai
// con los agentes, skills, comandos y reglas propios de un proyecto.
func cmdProject(args []string) {
	sub, dir := "status", "."
	if len(args) > 0 {
		sub = args[0]
	}
	if len(args) > 1 {
		dir = args[1]
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		die("%v", err)
	}
	all := loadClients()
	switch sub {
	case "init":
		root := library.FindProject(abs)
		if root == "" {
			root = abs
			if top := gitTop(abs); top != "" {
				root = top
			}
		}
		src, err := library.InitProject(root)
		if err != nil {
			die("%v", err)
		}
		r := library.SyncProject(root, all)
		fmt.Printf("Carpeta del proyecto lista: %s\n", src)
		fmt.Println("Pon ahí skills/, agents/, commands/ y rules/ en el formato de la biblioteca y súbela con el repo.")
		fmt.Println("Cada persona con agentbus la verá en todos sus clientes al abrirlos en este proyecto.")
		printLibraryIssues(r)
	case "sync":
		root := library.FindProject(abs)
		if root == "" {
			die("no hay carpeta %s en %s ni en sus carpetas superiores (créala con `agentbus project init`)", library.ProjectDir, abs)
		}
		r := library.SyncProject(root, all)
		fmt.Printf("%s: %d enlaces nuevos, %d eliminados\n", root, len(r.Created), len(r.Removed))
		for _, l := range r.Created {
			rel, _ := filepath.Rel(root, l.Target)
			fmt.Printf("  + %s  (%s)\n", rel, l.Client)
		}
		for _, l := range r.Removed {
			rel, _ := filepath.Rel(root, l.Target)
			fmt.Printf("  - %s\n", rel)
		}
		printLibraryIssues(r)
	case "status":
		root := library.FindProject(abs)
		if root == "" {
			fmt.Printf("%s no tiene carpeta %s (créala con `agentbus project init`).\n", abs, library.ProjectDir)
		} else {
			r := library.SyncProject(root, all)
			links := library.ProjectStatus()[root]
			fmt.Printf("Proyecto: %s\n", root)
			byClient := map[string]int{}
			for _, l := range links {
				byClient[l.Client]++
			}
			for _, c := range all {
				if n := byClient[c.ID]; n > 0 {
					fmt.Printf("  %-22s %d elementos\n", c.Name, n)
				}
			}
			if len(links) == 0 {
				fmt.Println("  (sin elementos: la carpeta está vacía o no hay clientes instalados)")
			}
			printLibraryIssues(r)
		}
		var others []string
		for p := range library.ProjectStatus() {
			if p != root {
				others = append(others, p)
			}
		}
		if len(others) > 0 {
			sort.Strings(others)
			fmt.Println("Otros proyectos enlazados:")
			for _, p := range others {
				fmt.Println("  " + p)
			}
		}
	default:
		die("subcomando desconocido %q (status, init, sync)", sub)
	}
}

// gitTop devuelve la raíz del repo git que contiene dir.
func gitTop(dir string) string {
	for d := dir; ; {
		if paths.Exists(filepath.Join(d, ".git")) {
			return d
		}
		parent := filepath.Dir(d)
		if parent == d {
			return ""
		}
		d = parent
	}
}

// cmdLibraryPath: `agentbus library path [ruta] [--os linux|darwin|windows|default]`
func cmdLibraryPath(args []string, all []clients.Client) {
	goos, value := "", ""
	for i := 0; i < len(args); i++ {
		switch {
		case args[i] == "--os" && i+1 < len(args):
			goos = args[i+1]
			i++
		case strings.HasPrefix(args[i], "--os="):
			goos = strings.TrimPrefix(args[i], "--os=")
		default:
			value = args[i]
		}
	}
	if value == "" {
		fmt.Printf("Biblioteca en este sistema (%s): %s\n", runtime.GOOS, paths.Library())
		switch {
		case os.Getenv("AGENTBUS_LIBRARY") != "":
			fmt.Println("  (fijada por la variable AGENTBUS_LIBRARY)")
		case paths.LibrarySetting(runtime.GOOS) == "":
			fmt.Println("  (ubicación por defecto)")
		default:
			fmt.Println("  (configurada en " + paths.ConfigPath() + ")")
		}
		for _, o := range []string{"linux", "darwin", "windows", "default"} {
			if v := paths.LibrarySetting(o); v != "" && o != runtime.GOOS {
				fmt.Printf("  %s: %s\n", o, v)
			}
		}
		return
	}
	key := runtime.GOOS
	if goos != "" {
		if goos != "linux" && goos != "darwin" && goos != "windows" && goos != "default" {
			die("--os debe ser linux, darwin, windows o default")
		}
		key = goos
	}
	// Guardar para otro sistema (o "default" cuando este tiene ruta propia) no mueve nada aquí.
	if key != runtime.GOOS && (key != "default" || paths.HasOwnLibrarySetting(runtime.GOOS)) {
		if err := paths.SetLibrarySetting(key, value); err != nil {
			die("%v", err)
		}
		fmt.Printf("Guardado para %s: %s (se aplicará en esas máquinas si comparten %s)\n", key, value, paths.ConfigPath())
		return
	}
	if os.Getenv("AGENTBUS_LIBRARY") != "" {
		die("la variable AGENTBUS_LIBRARY fija la biblioteca y tiene prioridad: quítala para usar `library path`")
	}
	moved, old, r, err := library.Relocate(value, key, all)
	if err != nil {
		die("%v", err)
	}
	if len(setup.ShellInstalled()) > 0 { // el PATH de scripts/ apunta a la biblioteca
		if _, err := setup.InstallShell(all, setup.Exe()); err != nil {
			fmt.Println("  ! shell:", err)
		}
	}
	if moved {
		fmt.Printf("Biblioteca movida: %s → %s\n", old, paths.Library())
	} else if old != paths.Library() {
		fmt.Printf("Biblioteca ahora en %s (ya tenía contenido; la anterior sigue en %s)\n", paths.Library(), old)
	} else {
		fmt.Printf("La biblioteca ya estaba en %s\n", paths.Library())
	}
	fmt.Printf("%d skills, %d agentes, %d enlaces actualizados en los clientes.\n", len(library.Skills()), len(library.Agents()), len(r.Created))
	printLibraryIssues(r)
}

func cmdAgents() {
	b := openBus()
	agents, err := b.Agents()
	if err != nil {
		die("%v", err)
	}
	if len(agents) == 0 {
		fmt.Println("No hay agentes conectados: abre un cliente (p. ej. `claude`) en cualquier terminal.")
		return
	}
	fmt.Printf("%-14s %-12s %-8s %-10s %-6s %s\n", "ID", "CLIENTE", "ESTADO", "ENTREGA", "PEND.", "DIRECTORIO")
	for _, a := range agents {
		p, _ := b.Pending(a.ID)
		fmt.Printf("%-14s %-12s %-8s %-10s %-6d %s\n", a.ID, a.Client, b.GetState(a.ID).State, a.Delivery, len(p), a.Cwd)
	}
}

func cmdSend(args []string) {
	if len(args) < 2 {
		die("uso: agentbus send <agente> <texto...>")
	}
	b := openBus()
	cwd, _ := os.Getwd()
	m := &bus.Message{From: "human", To: args[0], Kind: "message", Text: strings.Join(args[1:], " "), Cwd: cwd}
	if err := b.Send(m); err != nil {
		die("%v", err)
	}
	fmt.Printf("Enviado a %s (%s). %s\n", m.To, m.ID, b.DeliveryNote(m.To))
}

func cmdInbox(args []string) {
	if len(args) != 1 {
		die("uso: agentbus inbox <agente>")
	}
	msgs, err := openBus().Pending(args[0])
	if err != nil {
		die("%v", err)
	}
	if len(msgs) == 0 {
		fmt.Println("Sin mensajes pendientes.")
	}
	for _, m := range msgs {
		fmt.Println(m.Render())
	}
}

func cmdLog(args []string) {
	if len(args) < 1 {
		die("uso: agentbus log <agente> [-n 10]")
	}
	fs := flag.NewFlagSet("log", flag.ExitOnError)
	n := fs.Int("n", 10, "número de mensajes")
	fs.Parse(args[1:])
	msgs, err := openBus().History(args[0], *n)
	if err != nil {
		die("%v", err)
	}
	for _, m := range msgs {
		fmt.Println(m.Render())
	}
}

func cmdHandoff(args []string) {
	if len(args) < 2 {
		die("uso: agentbus handoff export <id-mensaje> [-o archivo] | import <archivo.md> --to <agente>")
	}
	b := openBus()
	switch args[0] {
	case "export":
		fs := flag.NewFlagSet("export", flag.ExitOnError)
		out := fs.String("o", "HANDOFF.md", "archivo de salida ('-' para la salida estándar)")
		fs.Parse(args[2:])
		m, err := b.Get(args[1])
		if err != nil {
			die("%v", err)
		}
		if m.Handoff == nil {
			die("el mensaje %s no es un handoff", m.ID)
		}
		md := bus.HandoffMarkdown(m.From, m.Handoff, m.CreatedAt)
		if *out == "-" {
			fmt.Print(md)
			return
		}
		if err := os.WriteFile(*out, []byte(md), 0o644); err != nil {
			die("%v", err)
		}
		fmt.Printf("Handoff guardado en %s. Súbelo con git y la otra persona lo entrega con `agentbus handoff import %s --to <agente>`.\n", *out, *out)
	case "import":
		fs := flag.NewFlagSet("import", flag.ExitOnError)
		to := fs.String("to", "", "agente que lo recibe")
		fs.Parse(args[2:])
		if *to == "" {
			die("falta --to <agente>")
		}
		data, err := os.ReadFile(args[1])
		if err != nil {
			die("%v", err)
		}
		h, origin := bus.ParseHandoffMarkdown(string(data))
		if h.Goal == "" {
			die("%s no parece un handoff (falta el título '# Handoff: ...')", args[1])
		}
		cwd, _ := os.Getwd()
		h.Git = bus.GitSnapshot(cwd)
		note := fmt.Sprintf("Handoff importado desde %s", args[1])
		if origin != "" {
			note += fmt.Sprintf(" (lo escribió %s en otra sesión o máquina; revisa que el repo esté en la rama correcta)", origin)
		}
		m := &bus.Message{From: "human", To: *to, Kind: "handoff", Text: note, Handoff: h, Cwd: cwd}
		if err := b.Send(m); err != nil {
			die("%v", err)
		}
		fmt.Printf("Entregado a %s (%s)\n", *to, m.ID)
	default:
		die("subcomando desconocido %q", args[0])
	}
}

// cmdClean borra ya lo que el mantenimiento diario borra solo.
func cmdClean(args []string) {
	fs := flag.NewFlagSet("clean", flag.ExitOnError)
	days := fs.Int("days", int(setup.MessageRetention.Hours()/24), "borrar los mensajes leídos con más de estos días (0 = todos)")
	all := fs.Bool("all", false, "descartar también los mensajes pendientes sin leer")
	_ = fs.Parse(args)
	b, err := bus.Open()
	if err != nil {
		die("%v", err)
	}
	discarded := 0
	if *all {
		discarded = b.DiscardPending()
	}
	msgs, agents := b.Prune(time.Duration(*days) * 24 * time.Hour)
	fmt.Printf("Borrados %d mensajes y %d agentes cerrados.\n", msgs, agents)
	if discarded > 0 {
		fmt.Printf("Descartados %d mensajes sin leer.\n", discarded)
	}
}
