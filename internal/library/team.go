package library

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"agentbus/internal/paths"
)

// teamRepo es el repo git de la biblioteca del equipo. Se fija al compilar:
//
//	-ldflags "-X agentbus/internal/library.teamRepo=flitsas/flitai"
//
// En una máquina lo cambia AGENTBUS_LIBRARY_REPO ("none" lo desactiva).
var teamRepo = ""

// TeamRepo es el repo del equipo: "org/repo" (GitHub) o una URL git.
func TeamRepo() string {
	if v, ok := os.LookupEnv("AGENTBUS_LIBRARY_REPO"); ok {
		if v = strings.TrimSpace(v); v == "none" {
			return ""
		}
		return v
	}
	return teamRepo
}

// RepoURL convierte "org/repo" en la URL HTTPS de GitHub; el resto (URL git,
// ruta local) se deja tal cual.
func RepoURL(repo string) string {
	if repo == "" || strings.Contains(repo, "://") || strings.HasPrefix(repo, "git@") || filepath.IsAbs(repo) || paths.Exists(repo) {
		return repo
	}
	if strings.Count(repo, "/") == 1 {
		return "https://github.com/" + strings.TrimSuffix(repo, ".git") + ".git"
	}
	return repo
}

// githubCLI busca el GitHub CLI una sola vez por proceso.
var githubCLI = sync.OnceValue(paths.GitHubCLI)

// gitCmd prepara un comando git que se autentica en GitHub con la sesión de
// `gh` de la persona (como `gh auth setup-git`, pero solo para este comando:
// no toca su configuración de git). En segundo plano nunca pregunta nada: si
// faltan credenciales, falla.
func gitCmd(background bool, args ...string) *exec.Cmd {
	var pre []string
	if gh := githubCLI(); gh != "" {
		key := "credential.https://github.com.helper"
		pre = append(pre, "-c", key+"=", "-c", key+"=!"+strconv.Quote(filepath.ToSlash(gh))+" auth git-credential")
	}
	cmd := exec.Command("git", append(pre, args...)...)
	cmd.Env = append(os.Environ(), "GH_PROMPT_DISABLED=1", "GH_NO_UPDATE_NOTIFIER=1")
	if background {
		cmd.Env = append(cmd.Env, "GIT_TERMINAL_PROMPT=0", "GCM_INTERACTIVE=never")
		if os.Getenv("GIT_SSH_COMMAND") == "" {
			cmd.Env = append(cmd.Env, "GIT_SSH_COMMAND=ssh -o BatchMode=yes")
		}
	}
	return cmd
}

func runGit(background bool, args ...string) (string, error) {
	out, err := gitCmd(background, args...).CombinedOutput()
	text := strings.TrimSpace(string(out))
	if err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			return "", errors.New("git no está instalado")
		}
		return text, gitError(text, err)
	}
	return text, nil
}

// gitError resume los fallos habituales de git en una frase útil.
func gitError(out string, err error) error {
	low := strings.ToLower(out)
	switch {
	case strings.Contains(low, "no tracking information"), strings.Contains(low, "no such ref was fetched"):
		return errors.New("la rama actual de la biblioteca no sigue a una rama remota")
	case strings.Contains(low, "not possible to fast-forward"), strings.Contains(low, "diverg"):
		return errors.New("la biblioteca tiene commits locales que no están en el repo: súbelos (push o PR) o descártalos")
	case strings.Contains(low, "would be overwritten"):
		return errors.New("la biblioteca tiene cambios sin commit que chocan con los del equipo")
	case strings.Contains(low, "repository not found"), strings.Contains(low, "could not read username"),
		strings.Contains(low, "authentication failed"), strings.Contains(low, "permission denied"):
		return errors.New("sin acceso al repo: revisa `gh auth status` y que tu cuenta tenga acceso")
	}
	lines := strings.Split(out, "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if l := strings.TrimSpace(lines[i]); l != "" {
			return errors.New(strings.TrimPrefix(strings.TrimPrefix(l, "fatal: "), "error: "))
		}
	}
	return err
}

// ErrOwnContent: la biblioteca local tiene contenido propio y no se sustituye
// sola por la del equipo.
var ErrOwnContent = errors.New("la biblioteca local tiene contenido propio")

// scaffoldOnly indica si dir solo contiene lo que crea agentbus: las carpetas
// vacías, el README generado y la skill propia de agentbus.
func scaffoldOnly(dir string) bool {
	own := false
	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || own {
			return filepath.SkipAll
		}
		rel, _ := filepath.Rel(dir, p)
		rel = filepath.ToSlash(rel)
		switch {
		case rel == "." || d.Name() == ".DS_Store" || d.Name() == "Thumbs.db":
			return nil
		case rel == "skills/agentbus":
			return filepath.SkipDir
		case d.IsDir() && !strings.Contains(rel, "/"):
			return nil // skills/, agents/...: vale si están vacías
		case rel == "README.md":
			data, _ := os.ReadFile(p)
			own = string(data) != libraryReadme
		default:
			own = true
		}
		return nil
	})
	return !own
}

// AdoptTeam convierte la biblioteca en un clon del repo del equipo cuando
// todavía no es un repo git y no tiene nada propio (solo lo que crea agentbus).
// Devuelve el repo clonado, o "" si no hizo nada. Nunca aparta contenido de la
// persona: en ese caso devuelve ErrOwnContent y hace falta `agentbus library clone`.
func AdoptTeam(background bool) (string, error) {
	repo := TeamRepo()
	if repo == "" || IsGit() {
		return "", nil
	}
	lib := paths.Library()
	if paths.Exists(lib) && !scaffoldOnly(lib) {
		return "", ErrOwnContent
	}
	tmp := lib + ".clone-" + strconv.Itoa(os.Getpid())
	_ = os.RemoveAll(tmp)
	if _, err := runGit(background, "clone", "--quiet", RepoURL(repo), tmp); err != nil {
		_ = os.RemoveAll(tmp)
		return "", fmt.Errorf("git clone %s: %w", repo, err)
	}
	if err := replaceDir(lib, tmp); err != nil {
		_ = os.RemoveAll(tmp)
		return "", err
	}
	return repo, nil
}

// replaceDir pone src en el lugar de dst (que solo tiene la estructura vacía).
func replaceDir(dst, src string) error {
	if !paths.Exists(dst) {
		return os.Rename(src, dst)
	}
	old := dst + ".old-" + strconv.Itoa(os.Getpid())
	if err := os.Rename(dst, old); err != nil {
		return err
	}
	if err := os.Rename(src, dst); err != nil {
		_ = os.Rename(old, dst)
		return err
	}
	return os.RemoveAll(old)
}

// Update trae los cambios del repo de la biblioteca (git pull --ff-only).
// Nunca mezcla ni descarta nada: si hay commits o cambios locales que lo
// impiden, devuelve el motivo. changed indica si llegó algo nuevo.
func Update(background bool) (changed bool, err error) {
	if !IsGit() {
		return false, nil
	}
	lib := paths.Library()
	before, _ := runGit(background, "-C", lib, "rev-parse", "HEAD")
	if _, err := runGit(background, "-C", lib, "pull", "--ff-only", "--quiet"); err != nil {
		return false, err
	}
	after, _ := runGit(background, "-C", lib, "rev-parse", "HEAD")
	return before != after, nil
}

// Pull actualiza la biblioteca si es un repo git (para `agentbus library sync`).
func Pull() error {
	_, err := Update(false)
	return err
}
