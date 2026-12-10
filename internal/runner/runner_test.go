package runner

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDraftTerminalReports(t *testing.T) {
	for _, s := range []string{"\x1b[<35;10;5M", "\x1b[<0;1;1m\x1b[<35;2;2M", "\x1b[I", "\x1b[O", "\x1b[M #!", "\x1b[12;40R"} {
		var d draftTracker
		if human, _ := d.feed([]byte(s)); human || d.Len() != 0 {
			t.Errorf("%q es un evento de la terminal, no de la persona (human=%v len=%d)", s, human, d.Len())
		}
	}
	for _, s := range []string{"a", "\r", "\x1b", "\x1b[A", "hola\x1b[I", "\x1b[200~texto\x1b[201~"} {
		var d draftTracker
		if human, _ := d.feed([]byte(s)); !human {
			t.Errorf("%q es algo que tecleó la persona", s)
		}
	}
}

func TestDraftTypeAndDelete(t *testing.T) {
	var d draftTracker
	d.feed([]byte("hola"))
	if d.Len() != 4 {
		t.Fatalf("len = %d, quería 4", d.Len())
	}
	d.feed([]byte("\x7f\x7f\x7f\x7f\x7f\x08")) // borrar de más no baja de 0
	if d.Len() != 0 {
		t.Fatalf("teclear y borrar debe dejar 0, hay %d", d.Len())
	}
	d.feed([]byte("año")) // UTF-8: ñ son 2 bytes pero 1 carácter
	if d.Len() != 3 {
		t.Fatalf("len = %d, quería 3", d.Len())
	}
	d.feed([]byte("\x7f"))
	if d.Len() != 2 {
		t.Fatalf("len = %d, quería 2", d.Len())
	}
}

func TestDraftResets(t *testing.T) {
	for name, key := range map[string]string{"enter": "\r", "ctrl+c": "\x03", "ctrl+u": "\x15", "esc": "\x1b"} {
		var d draftTracker
		d.feed([]byte("texto"))
		d.feed([]byte(key))
		if d.Len() != 0 {
			t.Errorf("%s debe vaciar el borrador, quedan %d", name, d.Len())
		}
	}
	var d draftTracker
	if _, enter := d.feed([]byte("x\r")); !enter {
		t.Error("Enter no detectado")
	}
}

// Una secuencia de ratón SGR partida entre dos lecturas no es borrador.
func TestDraftSplitReport(t *testing.T) {
	seq := "\x1b[<35;120;45M"
	for cut := 1; cut < len(seq); cut++ {
		var d draftTracker
		d.feed([]byte(seq[:cut]))
		d.feed([]byte(seq[cut:]))
		if d.Len() != 0 {
			t.Errorf("partida en %d: borrador = %d, quería 0", cut, d.Len())
		}
	}
	var d draftTracker // X10 partido también
	d.feed([]byte("\x1b[M "))
	d.feed([]byte("#!"))
	if d.Len() != 0 {
		t.Errorf("X10 partido: borrador = %d", d.Len())
	}
	// Esc suelto seguido de texto: el texto sí cuenta.
	d = draftTracker{}
	d.feed([]byte("\x1b"))
	d.feed([]byte("a"))
	if d.Len() != 1 {
		t.Errorf("tras Esc, 'a' debe contar: %d", d.Len())
	}
}

// Una secuencia CSI o SS3 abortada por un ESC se reinicia: no deja borrador fantasma.
func TestDraftAbortedSequence(t *testing.T) {
	for _, in := range []string{"\x1b[<35;1\x1b[<0;2;3M", "\x1bO\x1b[I", "\x1b[1;\x1b[A"} {
		var d draftTracker
		d.feed([]byte(in))
		if d.Len() != 0 {
			t.Errorf("%q: borrador fantasma = %d", in, d.Len())
		}
	}
}

func TestDraftPaste(t *testing.T) {
	var d draftTracker
	if _, enter := d.feed([]byte("\x1b[200~uno\ndos\x1b[201~")); enter || d.Len() != 7 {
		t.Errorf("pegado: enter=%v len=%d, quería false/7", enter, d.Len())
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
