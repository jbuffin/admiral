package launcher

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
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
type GitCheckouts struct{}

func (GitCheckouts) Make(home, session, dir string) (path string, err error) {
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
	if out, err := exec.Command("git", "clone", "--shared", "--quiet", "--", dir, path).CombinedOutput(); err != nil {
		return fail("git clone of "+dir, out, err)
	}
	if out, err := exec.Command("git", "-C", path, "checkout", "--quiet", "-b", branch).CombinedOutput(); err != nil {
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
	if err := PrepareClone(path); err != nil {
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
// otherwise bind an unreadable /dev/null over the denied path, and on Linux an exclude for the placeholders it adds.
func PrepareClone(clone string) error {
	if err := os.WriteFile(filepath.Join(clone, ".git", "commondir"), []byte(".\n"), 0o644); err != nil {
		return err
	}
	return excludeSandboxPlaceholders(clone, runtime.GOOS)
}

// excludeSandboxPlaceholders keeps git from listing the placeholders the clone does not have; goos is a seam for the test.
func excludeSandboxPlaceholders(clone, goos string) error {
	if goos != "linux" {
		return nil
	}
	var lines strings.Builder
	for _, rel := range sandboxPlaceholders {
		if _, err := os.Lstat(filepath.Join(clone, filepath.FromSlash(rel))); err != nil {
			lines.WriteString("/" + rel + "\n")
		}
	}
	if lines.Len() == 0 {
		return nil
	}
	exclude := filepath.Join(clone, ".git", "info", "exclude")
	if err := os.MkdirAll(filepath.Dir(exclude), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(exclude, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	_, err = f.WriteString("\n" + lines.String())
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}
