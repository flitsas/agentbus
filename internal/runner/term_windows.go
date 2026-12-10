//go:build windows

package runner

import (
	"os"
	"time"

	pty "github.com/aymanbagabas/go-pty"
	"golang.org/x/sys/windows"
	"golang.org/x/term"
)

// enableVT activa el procesamiento de secuencias VT en la consola de Windows
// para que la salida del cliente (colores, cursor, TUI) se vea bien.
func enableVT() func() {
	h := windows.Handle(os.Stdout.Fd())
	var mode uint32
	if err := windows.GetConsoleMode(h, &mode); err != nil {
		return func() {}
	}
	_ = windows.SetConsoleMode(h, mode|windows.ENABLE_VIRTUAL_TERMINAL_PROCESSING|windows.DISABLE_NEWLINE_AUTO_RETURN)
	return func() { _ = windows.SetConsoleMode(h, mode) }
}

// watchResize: Windows no tiene SIGWINCH, así que se consulta el tamaño.
func watchResize(p pty.Pty, stop <-chan struct{}) {
	t := time.NewTicker(300 * time.Millisecond)
	defer t.Stop()
	lw, lh := -1, -1
	for {
		select {
		case <-stop:
			return
		case <-t.C:
			if w, h, err := term.GetSize(int(os.Stdout.Fd())); err == nil && (w != lw || h != lh) {
				lw, lh = w, h
				_ = p.Resize(w, h)
			}
		}
	}
}
