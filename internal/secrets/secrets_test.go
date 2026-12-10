package secrets

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestFileBackend(t *testing.T) {
	home := t.TempDir()
	t.Setenv("AGENTBUS_HOME", home)
	t.Setenv("AGENTBUS_SECRETS", "file")
	if _, err := Get("X"); err != ErrNotFound {
		t.Fatalf("%v", err)
	}
	if _, err := Set("mal nombre", "v"); err == nil {
		t.Fatal("nombre inválido aceptado")
	}
	backend, err := Set("ADO_PAT", "abc")
	if err != nil || backend != "file" {
		t.Fatalf("%v %v", backend, err)
	}
	if v, _ := Get("ADO_PAT"); v != "abc" {
		t.Fatalf("%q", v)
	}
	if l := List(); len(l) != 1 || l[0].Name != "ADO_PAT" {
		t.Fatalf("%+v", l)
	}
	if runtime.GOOS != "windows" {
		st, _ := os.Stat(filepath.Join(home, "secrets.json"))
		if st.Mode().Perm() != 0o600 {
			t.Fatalf("permisos %v", st.Mode().Perm())
		}
	}
	if err := Delete("ADO_PAT"); err != nil {
		t.Fatal(err)
	}
	if Has("ADO_PAT") || len(List()) != 0 {
		t.Fatal("no se borró")
	}
}
