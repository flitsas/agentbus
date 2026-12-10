package runner

import (
	"os"
	"path/filepath"
	"testing"
)

func TestTerminalReport(t *testing.T) {
	for _, s := range []string{"\x1b[<35;10;5M", "\x1b[<0;1;1m\x1b[<35;2;2M", "\x1b[I", "\x1b[O", "\x1b[M #!"} {
		if !terminalReport.MatchString(s) {
			t.Errorf("%q debería ser un evento de la terminal", s)
		}
	}
	for _, s := range []string{"a", "\r", "\x1b", "\x1b[A", "hola\x1b[I", "\x1b[200~texto\x1b[201~"} {
		if terminalReport.MatchString(s) {
			t.Errorf("%q es algo que tecleó la persona", s)
		}
	}
}

func TestTrusted(t *testing.T) {
	dir := t.TempDir()
	work := filepath.Join(dir, "work")
	_ = os.Mkdir(work, 0o755)
	cfg := filepath.Join(dir, "settings.json")
	_ = os.WriteFile(cfg, []byte(`{"trustedWorkspaces":["`+filepath.ToSlash(work)+`/"]}`), 0o600)
	if !trusted(cfg, "trustedWorkspaces", work) {
		t.Fatal("la carpeta está en la lista")
	}
	if trusted(cfg, "trustedWorkspaces", dir) || trusted(cfg, "otra", work) || trusted(filepath.Join(dir, "no"), "trustedWorkspaces", work) {
		t.Fatal("solo cuenta la carpeta exacta de la lista")
	}
}
