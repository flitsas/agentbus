//go:build !windows

package runner

import (
	"os"
	"os/signal"
	"syscall"

	pty "github.com/aymanbagabas/go-pty"
	"golang.org/x/term"
)

func enableVT() func() { return func() {} }

// watchResize propaga los cambios de tamaño de la terminal (SIGWINCH) al PTY.
func watchResize(p pty.Pty, stop <-chan struct{}) {
	ch := make(chan os.Signal, 1)
	signal.Notify(ch, syscall.SIGWINCH)
	defer signal.Stop(ch)
	for {
		select {
		case <-stop:
			return
		case <-ch:
			if w, h, err := term.GetSize(int(os.Stdout.Fd())); err == nil {
				_ = p.Resize(w, h)
			}
		}
	}
}
