// Package proc consulta el árbol de procesos de forma portable. Sirve para que
// el servidor MCP y los hooks sepan a qué agente pertenecen aunque haya varios
// en la misma carpeta: basta con subir por los procesos padre hasta encontrar
// el `agentbus run` (o el cliente) que está registrado en el bus.
package proc

import (
	"os"
	"path/filepath"
	"strings"
)

type Proc struct {
	PID  int
	PPID int
	Name string
}

// Ancestors devuelve los procesos padre de pid (sin incluirlo), del más
// cercano al más lejano, hasta max niveles.
func Ancestors(pid, max int) []Proc {
	var out []Proc
	seen := map[int]bool{pid: true}
	cur := pid
	for i := 0; i < max; i++ {
		p, err := Info(cur)
		if err != nil || p.PPID <= 1 || seen[p.PPID] {
			break
		}
		parent, err := Info(p.PPID)
		if err != nil {
			break
		}
		out = append(out, parent)
		seen[parent.PID] = true
		cur = parent.PID
	}
	return out
}

// SelfAncestors: los padres del proceso actual.
func SelfAncestors(max int) []Proc { return Ancestors(os.Getpid(), max) }

var shells = map[string]bool{
	"sh": true, "bash": true, "zsh": true, "dash": true, "fish": true, "ksh": true,
	"cmd": true, "powershell": true, "pwsh": true, "conhost": true, "env": true,
}

// IsShell indica si un nombre de proceso es un intérprete de comandos.
func IsShell(name string) bool {
	n := strings.ToLower(filepath.Base(name))
	n = strings.TrimSuffix(n, ".exe")
	n = strings.TrimPrefix(n, "-") // shells de login: "-bash"
	return shells[n]
}

// ClientAncestor devuelve el primer padre que no es un shell: cuando un
// cliente lanza un hook con `sh -c ...`, ese padre es el propio cliente.
func ClientAncestor() (Proc, bool) {
	for _, p := range SelfAncestors(6) {
		if !IsShell(p.Name) && !strings.EqualFold(strings.TrimSuffix(p.Name, ".exe"), "agentbus") {
			return p, true
		}
	}
	return Proc{}, false
}

// TTY devuelve el terminal desde el que se puede escribir al proceso (su
// terminal de control, si es un pseudo-terminal) y si el proceso está en
// primer plano en él. path es "" cuando el proceso no tiene terminal (una app
// gráfica, un IDE) o no es un terminal donde tenga sentido teclear.
// Sirve para despertar a un cliente parado en una terminal escribiendo en ella.
func TTY(pid int) (path string, foreground bool) { return ttyOf(pid) }
