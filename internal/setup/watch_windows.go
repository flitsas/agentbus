package setup

import "errors"

// En Windows no hay un dispositivo de terminal al que escribir (ConPTY):
// el vigilante no se lanza (ver EnsureWatcher).
func injectTTY(tty, line string) error { return errors.New("no soportado en Windows") }
