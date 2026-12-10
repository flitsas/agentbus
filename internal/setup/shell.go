package setup

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"

	"agentbus/internal/cfgfile"
	"agentbus/internal/clients"
	"agentbus/internal/paths"
)

// La integración de shell define una función por cada comando de cliente con
// "wrap": true. Así, escribir `claude` (o `codex`, `agy`...) ejecuta
// `agentbus run claude ...`, que se conecta al bus si es una sesión interactiva
// y, si no lo es (`claude -p`, `codex exec`...), lanza el cliente tal cual.
// Se desactiva con AGENTBUS_DISABLE=1.

const (
	blockBegin = "# >>> agentbus >>>"
	blockEnd   = "# <<< agentbus <<<"
)

type wrapped struct{ cmd, id string }

func wrappedCommands(all []clients.Client) []wrapped {
	var out []wrapped
	for _, c := range all {
		if !c.Wrap {
			continue
		}
		primary := ""
		for i, cmd := range c.Commands {
			if !regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]*$`).MatchString(cmd) {
				continue
			}
			// Los nombres alternativos (p. ej. `agent` de Cursor) solo se
			// envuelven si son el mismo programa: un nombre tan genérico
			// podría ser otro programa en otra máquina.
			if i > 0 && primary != "" && !sameProgram(primary, cmd) {
				continue
			}
			if i == 0 {
				if p, err := exec.LookPath(cmd); err == nil {
					primary = p
				}
			}
			out = append(out, wrapped{cmd, c.ID})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].cmd < out[j].cmd })
	return out
}

func sameProgram(primaryPath, cmd string) bool {
	p, err := exec.LookPath(cmd)
	if err != nil {
		return false
	}
	a, err1 := filepath.EvalSymlinks(primaryPath)
	b, err2 := filepath.EvalSymlinks(p)
	return err1 == nil && err2 == nil && a == b
}

func shellDir() string { return filepath.Join(paths.Home(), "shell") }

func shQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

func psQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }

func scripts(all []clients.Client, bin string) map[string]string {
	w := wrappedCommands(all)
	var sh, fish, ps strings.Builder
	header := "Generado por `agentbus install`: no lo edites, se regenera.\n"
	scriptsDir := filepath.Join(paths.Library(), "scripts")

	sh.WriteString("# " + header)
	fmt.Fprintf(&sh, "# Scripts globales de la biblioteca\ncase \":$PATH:\" in *:%s:*) ;; *) export PATH=%s\":$PATH\" ;; esac\n", shQuote(scriptsDir), shQuote(scriptsDir))
	sh.WriteString("if [ -z \"${AGENTBUS_DISABLE:-}\" ] && [ -x " + shQuote(bin) + " ]; then\n")
	for _, x := range w {
		fmt.Fprintf(&sh, "  unalias %s 2>/dev/null\n  %s() { %s run %s \"$@\"; }\n", x.cmd, x.cmd, shQuote(bin), x.id)
	}
	sh.WriteString("fi\n")

	fish.WriteString("# " + header)
	fmt.Fprintf(&fish, "# Scripts globales de la biblioteca\nif not contains %s $PATH\n  set -gx PATH %s $PATH\nend\n", shQuote(scriptsDir), shQuote(scriptsDir))
	fish.WriteString("if not set -q AGENTBUS_DISABLE; and test -x " + shQuote(bin) + "\n")
	for _, x := range w {
		fmt.Fprintf(&fish, "  function %s --wraps %s\n    %s run %s $argv\n  end\n", x.cmd, x.cmd, shQuote(bin), x.id)
	}
	fish.WriteString("end\n")

	ps.WriteString("# " + header)
	fmt.Fprintf(&ps, "# Scripts globales de la biblioteca\n$__ab = %s\nif (($env:Path -split [IO.Path]::PathSeparator) -notcontains $__ab) { $env:Path = $__ab + [IO.Path]::PathSeparator + $env:Path }\n", psQuote(scriptsDir))
	ps.WriteString("if (-not $env:AGENTBUS_DISABLE -and (Test-Path -LiteralPath " + psQuote(bin) + ")) {\n")
	for _, x := range w {
		fmt.Fprintf(&ps, "  function global:%s { & %s run %s @args }\n", x.cmd, psQuote(bin), x.id)
	}
	ps.WriteString("}\n")

	return map[string]string{"agentbus.sh": sh.String(), "agentbus.fish": fish.String(), "agentbus.ps1": ps.String()}
}

// rcTarget es un archivo de arranque de shell y la línea que carga el script.
type rcTarget struct {
	path, line string
	create     bool
}

func rcTargets() []rcTarget {
	home, _ := os.UserHomeDir()
	dir := shellDir()
	var out []rcTarget
	userShell := filepath.Base(os.Getenv("SHELL"))
	if runtime.GOOS != "windows" {
		shLine := "[ -f " + shQuote(filepath.Join(dir, "agentbus.sh")) + " ] && . " + shQuote(filepath.Join(dir, "agentbus.sh"))
		for _, rc := range []struct{ file, shell string }{{".bashrc", "bash"}, {".zshrc", "zsh"}} {
			p := filepath.Join(home, rc.file)
			out = append(out, rcTarget{path: p, line: shLine, create: userShell == rc.shell})
		}
		// fish carga solo los archivos de conf.d: se escribe ahí directamente.
	}
	// PowerShell (Windows, y también pwsh en Linux/macOS si está instalado).
	for _, exe := range []string{"pwsh", "powershell"} {
		if _, err := exec.LookPath(exe); err != nil {
			continue
		}
		out2, err := exec.Command(exe, "-NoProfile", "-NonInteractive", "-Command", "$PROFILE.CurrentUserAllHosts").Output()
		if err != nil {
			continue
		}
		if p := strings.TrimSpace(string(out2)); p != "" {
			line := ". " + psQuote(filepath.Join(dir, "agentbus.ps1"))
			out = append(out, rcTarget{path: p, line: "if (Test-Path " + psQuote(filepath.Join(dir, "agentbus.ps1")) + ") { " + line + " }", create: true})
		}
	}
	return out
}

func fishConf() string {
	home, _ := os.UserHomeDir()
	base := os.Getenv("XDG_CONFIG_HOME")
	if base == "" {
		base = filepath.Join(home, ".config")
	}
	return filepath.Join(base, "fish", "conf.d", "agentbus.fish")
}

var blockRe = regexp.MustCompile(`(?s)\n?` + regexp.QuoteMeta(blockBegin) + `.*?` + regexp.QuoteMeta(blockEnd) + `\n?`)

func setRCBlock(path, line string) (bool, error) {
	data, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return false, err
	}
	text := string(data)
	stripped := text
	if blockRe.MatchString(text) {
		stripped = strings.TrimRight(blockRe.ReplaceAllString(text, "\n"), "\n")
		if stripped != "" {
			stripped += "\n"
		}
	}
	out := stripped
	if line != "" {
		if out != "" && !strings.HasSuffix(out, "\n") {
			out += "\n"
		}
		if out != "" {
			out += "\n"
		}
		out += blockBegin + "\n" + line + "\n" + blockEnd + "\n"
	}
	if out == text {
		return false, nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return false, err
	}
	return true, cfgfile.WriteAtomic(path, []byte(out), 0o644)
}

// InstallShell escribe los scripts y los carga desde los archivos de arranque.
func InstallShell(all []clients.Client, bin string) (Result, error) {
	var r Result
	if err := os.MkdirAll(shellDir(), 0o755); err != nil {
		return r, err
	}
	for name, content := range scripts(all, bin) {
		if err := cfgfile.WriteAtomic(filepath.Join(shellDir(), name), []byte(content), 0o644); err != nil {
			return r, err
		}
	}
	for _, t := range rcTargets() {
		if !paths.Exists(t.path) && !t.create {
			continue
		}
		changed, err := setRCBlock(t.path, t.line)
		if err != nil {
			r.warn("%s: %v", t.path, err)
			continue
		}
		if changed {
			r.add("shell: %s", t.path)
		}
	}
	if fc := fishConf(); paths.Exists(filepath.Dir(filepath.Dir(fc))) {
		data, _ := os.ReadFile(filepath.Join(shellDir(), "agentbus.fish"))
		old, _ := os.ReadFile(fc)
		if string(old) != string(data) {
			if err := os.MkdirAll(filepath.Dir(fc), 0o755); err == nil && cfgfile.WriteAtomic(fc, data, 0o644) == nil {
				r.add("shell: %s", fc)
			}
		}
	}
	var cmds []string
	for _, w := range wrappedCommands(all) {
		cmds = append(cmds, w.cmd)
	}
	r.add("shell: comandos conectados al bus: %s", strings.Join(cmds, ", "))
	return r, nil
}

// UninstallShell quita los bloques de los archivos de arranque y los scripts.
func UninstallShell() Result {
	var r Result
	for _, t := range rcTargets() {
		if changed, err := setRCBlock(t.path, ""); err != nil {
			r.warn("%s: %v", t.path, err)
		} else if changed {
			r.add("shell: limpiado %s", t.path)
		}
	}
	if fc := fishConf(); paths.Exists(fc) {
		_ = os.Remove(fc)
		r.add("shell: eliminado %s", fc)
	}
	_ = os.RemoveAll(shellDir())
	return r
}

// ShellInstalled indica si algún archivo de arranque carga agentbus.
func ShellInstalled() []string {
	var out []string
	for _, t := range rcTargets() {
		if cfgfile.FileHas(t.path, blockBegin) {
			out = append(out, t.path)
		}
	}
	if paths.Exists(fishConf()) {
		out = append(out, fishConf())
	}
	return out
}
