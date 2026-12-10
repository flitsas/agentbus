//go:build !windows

package runner

import (
	"os"
	"syscall"
)

// execDirect reemplaza el proceso actual por el cliente (uso no interactivo).
func execDirect(path string, args []string) (int, error) {
	err := syscall.Exec(path, append([]string{path}, args...), os.Environ())
	return 1, err
}
