//go:build linux

package proc

import "testing"

func TestPtsPath(t *testing.T) {
	dev := func(major, minor uint64) uint64 {
		// inverso de gnu_dev_major/minor
		return minor&0xff | (major&0xfff)<<8 | (minor&0xffffff00)<<12 | (major&0xfffff000)<<32
	}
	cases := []struct {
		ttyNr uint64
		want  string
	}{
		{dev(136, 0), "/dev/pts/0"},
		{dev(136, 5), "/dev/pts/5"},
		{dev(137, 3), "/dev/pts/259"},
		{dev(143, 255), "/dev/pts/2047"},
		{dev(4, 1), "/dev/tty1"},
		{0, ""},          // sin terminal
		{dev(5, 0), ""},  // /dev/tty (el propio, no escribible por ruta fija)
		{dev(1, 3), ""},  // /dev/ttyS0 y otros: no
		{dev(4, 64), ""}, // fuera de rango de consolas
	}
	for _, c := range cases {
		if got := ptsPath(c.ttyNr); got != c.want {
			t.Errorf("ptsPath(%d) = %q, esperado %q", c.ttyNr, got, c.want)
		}
	}
}

func TestTTYSinTerminal(t *testing.T) {
	// El proceso del test corre sin terminal de control en CI, pero puede
	// tenerlo en una terminal interactiva: solo se comprueba que no falla.
	TTY(1)
}
