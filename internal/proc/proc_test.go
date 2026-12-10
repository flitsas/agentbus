package proc

import (
	"os"
	"testing"
)

func TestSelfInfo(t *testing.T) {
	p, err := Info(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	if p.PPID != os.Getppid() {
		t.Fatalf("ppid = %d, esperado %d", p.PPID, os.Getppid())
	}
	if !Alive(os.Getpid()) {
		t.Fatal("el propio proceso debería estar vivo")
	}
	if len(SelfAncestors(5)) == 0 {
		t.Fatal("se esperaba al menos un ancestro")
	}
}

func TestIsShell(t *testing.T) {
	for _, n := range []string{"bash", "-zsh", "cmd.exe", "pwsh.exe", "/bin/sh"} {
		if !IsShell(n) {
			t.Errorf("%s debería ser shell", n)
		}
	}
	for _, n := range []string{"claude", "node", "codex.exe"} {
		if IsShell(n) {
			t.Errorf("%s no es shell", n)
		}
	}
}
