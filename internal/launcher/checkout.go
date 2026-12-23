package launcher

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/jbuffin/admiral/internal/childenv"
)

// sandboxPlaceholders are the paths Claude Code 2.1.346's Linux sandbox binds /dev/null over, inside the sandbox only, when the
// project root lacks them; git sees each as an untracked device file and `git add -A` fails on it.
var sandboxPlaceholders = []string{
	".bash_profile", ".bashrc", ".gitconfig", ".gitmodules", ".idea", ".mcp.json", ".profile", ".ripgreprc", ".vscode", ".zprofile", ".zshrc",
	".claude/agents", ".claude/commands", ".claude/hooks", ".claude/launch.json", ".claude/loop.md", ".claude/output-styles", ".claude/routines",
	".claude/scheduled_tasks.json", ".claude/settings.json", ".claude/settings.local.json", ".claude/skills", ".claude/workflows",
}

// GitCheckouts makes a restricted ship's checkout as a shared clone of the request's directory, so the
// ship's .git sits inside its cwd and nothing is written under the directory's own .git.
type GitCheckouts struct {
	// GOOS is the host the sandbox placeholders are written for; empty is this host. A test sets it.
	GOOS string
}

func (g GitCheckouts) Make(home, session, dir string) (path string, err error) {
	if session == "." || !filepath.IsLocal(session) || strings.ContainsRune(session, filepath.Separator) {
		return "", fmt.Errorf("%q is not a name a ship can have", session)
	}
	home, err = filepath.Abs(home)
	if err != nil {
		return "", err
	}
	path = filepath.Join(home, "checkouts", session)
	if _, err := os.Lstat(path); err == nil {
		return "", fmt.Errorf("%s already exists", path)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return "", err
	}
	branch := "admiral/" + session
	fail := func(what string, out []byte, err error) (string, error) {
		_ = os.RemoveAll(path)
		return "", fmt.Errorf("%s: %v: %s", what, err, strings.TrimSpace(string(out)))
	}
	// LF, recorded in the clone: the neutral git that reads it skips the user's and system config, so CRLF files would read as changed.
	git := func(args ...string) ([]byte, error) {
		cmd := exec.Command("git", args...)
		cmd.Env = childenv.Base()
		return cmd.CombinedOutput()
	}
	if out, err := git("clone", "--shared", "--quiet", "-c", "core.autocrlf=false", "-c", "core.eol=lf", "--", dir, path); err != nil {
		return fail("git clone of "+dir, out, err)
	}
	if out, err := git("-C", path, "checkout", "--quiet", "-b", branch); err != nil {
		return fail("git checkout -b "+branch, out, err)
	}
	if err := ignoreSubmodules(filepath.Join(path, ".git", "config")); err != nil {
		return fail("config", nil, err)
	}
	exclude := filepath.Join(path, ".git", "info", "exclude")
	if err := os.MkdirAll(filepath.Dir(exclude), 0o755); err != nil {
		return fail("exclude", nil, err)
	}
	f, err := os.OpenFile(exclude, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err == nil {
		_, err = f.WriteString("\n.admiral/\n")
		if cerr := f.Close(); err == nil {
			err = cerr
		}
	}
	if err != nil {
		return fail("exclude", nil, err)
	}
	goos := g.GOOS
	if goos == "" {
		goos = runtime.GOOS
	}
	if err := prepareClone(path, goos); err != nil {
		return fail("preparing the clone", nil, err)
	}
	// Claude's cwd is the real path, which the sandbox and permission rules must match.
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return fail("resolving the checkout", nil, err)
	}
	return real, nil
}

// PrepareClone makes a fresh restricted clone usable to git under the sandbox: a commondir of "." where the sandbox would
// otherwise bind an unreadable /dev/null over the denied path, and on Linux the exclude list for the placeholders it adds.
func PrepareClone(clone string) error { return prepareClone(clone, runtime.GOOS) }

func prepareClone(clone, goos string) error {
	if err := os.WriteFile(filepath.Join(clone, ".git", "commondir"), []byte(".\n"), 0o644); err != nil {
		return err
	}
	return writeSandboxExclude(clone, goos)
}

// sandboxExcludePath is the file only the ship's git reads, through core.excludesFile; info/exclude stays Admiral's own git's view.
func sandboxExcludePath(clone string) string {
	return filepath.Join(clone, ".git", "info", "sandbox-exclude")
}

// writeSandboxExclude lists, for the ship's git, the placeholders the clone does not have; off Linux it removes any such file.
// goos is a seam for the test.
func writeSandboxExclude(clone, goos string) error {
	root, err := os.OpenRoot(clone)
	if err != nil {
		return err
	}
	defer root.Close()
	return writeSandboxExcludeIn(root, goos)
}

func writeSandboxExcludeIn(root *os.Root, goos string) error {
	rel := filepath.Join(".git", "info", "sandbox-exclude")
	if err := root.Remove(rel); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if goos != "linux" {
		return nil
	}
	var lines strings.Builder
	for _, p := range sandboxPlaceholders {
		if _, err := root.Lstat(filepath.FromSlash(p)); err != nil {
			lines.WriteString("/" + p + "\n")
		}
	}
	if err := root.MkdirAll(filepath.Join(".git", "info"), 0o755); err != nil {
		return err
	}
	return root.WriteFile(rel, []byte(lines.String()), 0o644)
}

func (l *Launcher) hostOS() string {
	if l.GOOS != "" {
		return l.GOOS
	}
	return runtime.GOOS
}
