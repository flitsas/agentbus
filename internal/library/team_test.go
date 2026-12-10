package library

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"agentbus/internal/paths"
)

// teamSetup crea un HOME vacío y un repo "del equipo" con una skill.
func teamSetup(t *testing.T) (origin string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git no está instalado")
	}
	h := t.TempDir()
	t.Setenv("HOME", h)
	t.Setenv("USERPROFILE", h)
	t.Setenv("AGENTBUS_HOME", filepath.Join(h, ".agentbus"))
	t.Setenv("AGENTBUS_LIBRARY", filepath.Join(h, "biblioteca"))
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	for _, k := range []string{"GIT_AUTHOR_NAME", "GIT_COMMITTER_NAME"} {
		t.Setenv(k, "Prueba")
	}
	for _, k := range []string{"GIT_AUTHOR_EMAIL", "GIT_COMMITTER_EMAIL"} {
		t.Setenv(k, "prueba@example.com")
	}
	origin = filepath.Join(t.TempDir(), "equipo")
	git(t, "", "init", "--quiet", origin)
	commitSkill(t, origin, "s1")
	t.Setenv("AGENTBUS_LIBRARY_REPO", origin)
	return origin
}

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	if dir != "" {
		args = append([]string{"-C", dir}, args...)
	}
	out, err := exec.Command("git", args...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func commitSkill(t *testing.T, repo, name string) {
	t.Helper()
	dir := filepath.Join(repo, "skills", name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte("---\nname: "+name+"\n---\nx"), 0o644); err != nil {
		t.Fatal(err)
	}
	git(t, repo, "add", "-A")
	git(t, repo, "commit", "--quiet", "-m", "skill "+name)
}

func TestScaffoldOnly(t *testing.T) {
	teamSetup(t)
	if err := Ensure(); err != nil {
		t.Fatal(err)
	}
	lib := paths.Library()
	if !scaffoldOnly(lib) {
		t.Fatal("la estructura recién creada debería contar como vacía")
	}
	readme := filepath.Join(lib, "README.md")
	_ = os.WriteFile(readme, []byte("mi README"), 0o644)
	if scaffoldOnly(lib) {
		t.Fatal("un README cambiado es contenido propio")
	}
	_ = os.WriteFile(readme, []byte(libraryReadme), 0o644)
	_ = os.WriteFile(filepath.Join(lib, "agents", "mio.md"), []byte("x"), 0o644)
	if scaffoldOnly(lib) {
		t.Fatal("un agente es contenido propio")
	}
}

func TestAdoptTeamAndUpdate(t *testing.T) {
	origin := teamSetup(t)
	if err := Ensure(); err != nil {
		t.Fatal(err)
	}
	repo, err := AdoptTeam(true)
	if err != nil || repo != origin {
		t.Fatalf("AdoptTeam = %q, %v", repo, err)
	}
	if !IsGit() || !slices.Contains(Skills(), "s1") {
		t.Fatalf("no quedó clonada: git=%v skills=%v", IsGit(), Skills())
	}
	if entries, _ := filepath.Glob(paths.Library() + ".*"); len(entries) != 0 {
		t.Fatalf("quedaron restos junto a la biblioteca: %v", entries)
	}
	if repo, err := AdoptTeam(true); repo != "" || err != nil {
		t.Fatalf("una biblioteca que ya es repo no se vuelve a clonar: %q, %v", repo, err)
	}

	if changed, err := Update(true); changed || err != nil {
		t.Fatalf("sin cambios en el repo: changed=%v err=%v", changed, err)
	}
	commitSkill(t, origin, "s2")
	if changed, err := Update(true); !changed || err != nil {
		t.Fatalf("debería traer s2: changed=%v err=%v", changed, err)
	}
	if !slices.Contains(Skills(), "s2") {
		t.Fatalf("skills = %v", Skills())
	}

	// Commits locales que no están en el repo: no se mezclan, se avisa.
	commitSkill(t, paths.Library(), "local")
	commitSkill(t, origin, "s3")
	if _, err := Update(true); err == nil || !strings.Contains(err.Error(), "commits locales") {
		t.Fatalf("err = %v", err)
	}
}

func TestAdoptTeamKeepsOwnContent(t *testing.T) {
	teamSetup(t)
	if err := Ensure(); err != nil {
		t.Fatal(err)
	}
	mine := filepath.Join(paths.Library(), "agents", "mio.md")
	_ = os.WriteFile(mine, []byte("x"), 0o644)
	if _, err := AdoptTeam(true); !errors.Is(err, ErrOwnContent) {
		t.Fatalf("err = %v", err)
	}
	if IsGit() || !paths.Exists(mine) {
		t.Fatal("no debe tocar una biblioteca con contenido propio")
	}
	// `library clone` sí la aparta y trae la del equipo.
	moved, err := Clone("")
	if err != nil || moved == "" || !paths.Exists(filepath.Join(moved, "agents", "mio.md")) || !IsGit() {
		t.Fatalf("Clone = %q, %v", moved, err)
	}
}

func TestAdoptTeamNoRepo(t *testing.T) {
	teamSetup(t)
	t.Setenv("AGENTBUS_LIBRARY_REPO", "none")
	if repo, err := AdoptTeam(true); repo != "" || err != nil || IsGit() {
		t.Fatalf("sin repo del equipo no hace nada: %q, %v", repo, err)
	}
}

func TestRepoURL(t *testing.T) {
	for in, want := range map[string]string{
		"flitsas/flitai":                    "https://github.com/flitsas/flitai.git",
		"git@github.com:flitsas/flitai.git": "git@github.com:flitsas/flitai.git",
		"https://example.com/x/y.git":       "https://example.com/x/y.git",
	} {
		if got := RepoURL(in); got != want {
			t.Errorf("RepoURL(%q) = %q", in, got)
		}
	}
}
