//go:build windows

package runner

import (
	"errors"
	"os"
	"os/exec"
	"os/signal"
)

// execDirect lanza el cliente heredando la consola (uso no interactivo).
func execDirect(path string, args []string) (int, error) {
	cmd := exec.Command(path, args...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	signal.Ignore(os.Interrupt) // Ctrl+C lo gestiona el cliente
	err := cmd.Run()
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return ee.ExitCode(), nil
	}
	if err != nil {
		return 1, err
	}
	return 0, nil
}
