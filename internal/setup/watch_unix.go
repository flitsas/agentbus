//go:build !windows

package setup

import (
	"os"
	"time"

	"golang.org/x/sys/unix"
)

// injectTTY escribe una línea en un pseudo-terminal y la envía con Enter,
// como si la persona la hubiera tecleado. O_NOCTTY evita que el terminal pase
// a ser el de control del vigilante.
func injectTTY(tty, line string) error {
	f, err := os.OpenFile(tty, os.O_WRONLY|unix.O_NOCTTY, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	if _, err := f.WriteString(line); err != nil {
		return err
	}
	// Pausa para que el cliente no junte el Enter con el texto (como en runner).
	time.Sleep(400 * time.Millisecond)
	_, err = f.WriteString("\r")
	return err
}
