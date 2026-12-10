package paths

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// GitHubCLI devuelve la ruta del GitHub CLI. No basta con buscar "gh" en el
// PATH: puede haber otro programa con ese nombre antes (p. ej. un script que
// abre el repo en el navegador), así que se comprueba que responda "gh version".
func GitHubCLI() string {
	name := "gh"
	if runtime.GOOS == "windows" {
		name = "gh.exe"
	}
	dirs := filepath.SplitList(os.Getenv("PATH"))
	dirs = append(dirs, "/usr/bin", "/usr/local/bin", "/opt/homebrew/bin", "/home/linuxbrew/.linuxbrew/bin",
		filepath.Join(os.Getenv("ProgramFiles"), "GitHub CLI"))
	seen := map[string]bool{}
	for _, d := range dirs {
		p := filepath.Join(d, name)
		if d == "" || seen[p] {
			continue
		}
		seen[p] = true
		if st, err := os.Stat(p); err != nil || st.IsDir() {
			continue
		}
		cmd := exec.Command(p, "--version")
		cmd.Env = append(os.Environ(), "GH_PROMPT_DISABLED=1", "GH_NO_UPDATE_NOTIFIER=1")
		if out, err := cmd.Output(); err == nil && strings.HasPrefix(string(out), "gh version") {
			return p
		}
	}
	return ""
}
