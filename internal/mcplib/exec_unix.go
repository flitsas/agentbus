//go:build !windows

package mcplib

import "syscall"

// execProcess reemplaza este proceso por el servidor: el cliente queda
// hablando directamente con él.
func execProcess(path string, args, env []string) error {
	return syscall.Exec(path, append([]string{path}, args...), env)
}
