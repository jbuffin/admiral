package childenv

import (
	"context"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
)

// Find is the path of the program name by goos's rules: on env's PATH, then on each fallback's, and
// on Windows then in the Tailscale and GitHub CLI folders under their Program Files. It names no
// batch file for git, gh or tailscale. A nil runnable reads the disk.
func Find(goos, name string, env []string, runnable func(path string) bool, fallbacks ...[]string) (string, error) {
	if runnable == nil {
		runnable = Runnable(goos)
	}
	envs := append([][]string{env}, fallbacks...)
	var candidates []string
	if goos == "windows" {
		var dirs, installed []string
		for _, e := range envs {
			list, _ := Lookup(e, "PATH")
			dirs = append(dirs, SplitWindowsPath(list)...)
			// An installer may leave these off PATH.
			if programs, _ := Lookup(e, "ProgramFiles"); programs != "" {
				installed = append(installed, programs+`\Tailscale`, programs+`\GitHub CLI`)
			}
		}
		pathext, _ := Lookup(env, "PATHEXT")
		for _, dir := range append(dirs, installed...) {
			if WindowsAbs(dir) { // a relative entry would resolve against whatever the cwd is
				base := strings.ReplaceAll(strings.TrimRight(dir, `\/`)+`\`+name, "/", `\`)
				candidates = append(candidates, WindowsNames(base, pathext)...)
			}
		}
		if noBatch(name) {
			candidates = slices.DeleteFunc(candidates, IsBatch)
		}
	} else {
		for _, e := range envs {
			list, _ := Lookup(e, "PATH")
			for _, dir := range strings.Split(list, ":") {
				if path.IsAbs(dir) {
					candidates = append(candidates, path.Join(dir, name))
				}
			}
		}
	}
	for _, p := range candidates {
		if runnable(p) {
			return p, nil
		}
	}
	return "", &exec.Error{Name: name, Err: exec.ErrNotFound}
}

// noBatch reports the programs given names from a remote, which cmd.exe would read again as commands.
func noBatch(name string) bool {
	switch strings.ToLower(name) {
	case "git", "gh", "tailscale":
		return true
	}
	return false
}

// Runnable reports whether the file at a path can be started, by goos's rules.
func Runnable(goos string) func(path string) bool {
	return func(p string) bool {
		if goos != "windows" {
			_, err := exec.LookPath(p)
			return err == nil
		}
		st, err := os.Stat(p)
		return err == nil && !st.IsDir()
	}
}

// LookPath is exec.LookPath with a bare name looked up in Base, not on this process's PATH.
func LookPath(name string) (string, error) { return lookPath(name, Base()) }

func lookPath(name string, env []string) (string, error) {
	if filepath.Base(name) != name {
		return exec.LookPath(name)
	}
	return Find(runtime.GOOS, name, env, nil)
}

// Command is exec.CommandContext in Base, with the program found by LookPath.
func Command(ctx context.Context, name string, args ...string) *exec.Cmd {
	env := Base()
	found, err := lookPath(name, env)
	if err != nil {
		found = name
	}
	cmd := exec.CommandContext(ctx, found, args...)
	// Over whatever exec found for a bare name on this process's PATH.
	// cmd.exe would look a batch file's bare name up again, starting in the current folder.
	if !IsBatch(found) {
		cmd.Args[0] = name
	}
	cmd.Err, cmd.Env = err, env
	return cmd
}
