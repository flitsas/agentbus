//go:build windows

package mcplib

import (
	"errors"
	"os"
	"os/exec"
)

// execProcess lanza el servidor heredando la entrada y salida estándar y
// termina con su mismo código de salida (Windows no tiene exec).
func execProcess(path string, args, env []string) error {
	cmd := exec.Command(path, args...)
	cmd.Env = env
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	err := cmd.Run()
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		os.Exit(ee.ExitCode())
	}
	if err != nil {
		return err
	}
	os.Exit(0)
	return nil
}
