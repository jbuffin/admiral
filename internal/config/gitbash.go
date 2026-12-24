package config

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/jbuffin/admiral/internal/childenv"
)

// GitBashEnv names the variable Claude Code reads its Git Bash from.
const GitBashEnv = "CLAUDE_CODE_GIT_BASH_PATH"

const installGitBash = "install Git for Windows with `winget install Git.Git`"

var errNoGitBash = errors.New("claude needs Git Bash on Windows, and none was found: " + installGitBash)

// FindGitBash is Git Bash's bash.exe on goos; getenv and isFile are the machine it looks at.
func FindGitBash(goos string, getenv func(string) string, isFile func(string) bool) (string, bool) {
	if goos != "windows" {
		return "", false
	}
	if p := getenv(GitBashEnv); isGitBash(p, isFile) {
		return p, true
	}
	under := func(dir string, rest ...string) string {
		return strings.TrimRight(dir, `\/`) + `\` + strings.Join(rest, `\`)
	}
	var candidates []string
	for _, root := range [][]string{{"ProgramFiles"}, {"ProgramFiles(x86)"}, {"LOCALAPPDATA", "Programs"}} {
		if dir := getenv(root[0]); childenv.WindowsAbs(dir) {
			candidates = append(candidates, under(dir, append(root[1:], "Git", "bin", "bash.exe")...))
		}
	}
	// bash.exe itself is never searched for on PATH, where WSL's answers to the name.
	for _, dir := range childenv.SplitWindowsPath(getenv("PATH")) {
		if !childenv.WindowsAbs(dir) || !isFile(under(dir, "git.exe")) {
			continue
		}
		dir = strings.TrimRight(dir, `\/`)
		i := strings.LastIndexAny(dir, `\/`)
		if i <= 0 {
			continue
		}
		root := strings.TrimRight(dir[:i], `\/`)
		// Any local user can make a folder at a drive root, so the parent has to look like Git for Windows.
		if len(root) == 2 && root[1] == ':' || !isFile(under(root, "cmd", "git.exe")) && !isFile(under(root, "git-bash.exe")) {
			continue
		}
		candidates = append(candidates, under(root, "bin", "bash.exe"))
	}
	for _, p := range candidates {
		if isGitBash(p, isFile) {
			return p, true
		}
	}
	return "", false
}

func isGitBash(p string, isFile func(string) bool) bool {
	f := strings.ToLower(strings.ReplaceAll(p, "/", `\`))
	wsl := strings.HasSuffix(f, `\system32\bash.exe`) || strings.HasSuffix(f, `\windowsapps\bash.exe`)
	return childenv.WindowsAbs(p) && strings.HasSuffix(f, `\bash.exe`) && !wsl && isFile(p)
}

// GitBash is the Git Bash h's Claude launches run in on goos, "" where none is needed; a nil isFile reads the disk.
func (h Harness) GitBash(goos string, isFile func(string) bool) (string, error) {
	if goos != "windows" || h.Name != "claude" {
		return "", nil
	}
	if isFile == nil {
		isFile = func(p string) bool { st, err := os.Stat(p); return err == nil && !st.IsDir() }
	}
	own := func(name string) string {
		for k, v := range h.Env {
			if strings.EqualFold(k, name) {
				return v
			}
		}
		return ""
	}
	// A dock that names a shell gets that one or none, never another found in its place.
	if p := own(GitBashEnv); p != "" {
		if !isGitBash(p, isFile) {
			return "", fmt.Errorf("%s in this fleet's Claude env is %q, which is not Git Bash's bash.exe: correct or remove it, or %s", GitBashEnv, p, installGitBash)
		}
		return p, nil
	}
	base := childenv.Base()
	getenv := func(name string) string {
		if v := own(name); v != "" {
			return v
		}
		v, _ := childenv.Lookup(base, name)
		return v
	}
	if p, ok := FindGitBash(goos, getenv, isFile); ok {
		return p, nil
	}
	return "", errNoGitBash
}
