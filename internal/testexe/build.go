package testexe

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"testing"
)

// Build returns the main package pkg as a program in a cache folder that outlives the test and is shared by every
// worktree. It is never deleted: macOS's syspolicyd can crash when a program goes away while it checks it.
func Build(t testing.TB, pkg string) string {
	t.Helper()
	cache, err := os.UserCacheDir()
	if err != nil {
		t.Fatal(err)
	}
	bin, err := buildIn(filepath.Join(cache, "admiral-tests"), "", pkg)
	if err != nil {
		t.Fatal(err)
	}
	return bin
}

// Idle is a program that ignores its arguments and runs until its input closes, where Program may exit at once.
func Idle(t testing.TB) string {
	t.Helper()
	return Build(t, "github.com/jbuffin/admiral/internal/testexe/idle")
}

// buildIn is Build into the folder cache, with pkg named from the directory dir.
func buildIn(cache, dir, pkg string) (string, error) {
	// Without these two the build would differ by worktree path and by commit.
	flags := []string{"-trimpath", "-buildvcs=false"}
	// Go's build ID covers the source, every dependency, the Go version and the target.
	id, err := goTool(dir, append(append([]string{"list", "-export", "-f", "{{.ImportPath}} {{.BuildID}}"}, flags...), pkg)...)
	if err != nil {
		return "", err
	}
	importPath, _, _ := bytes.Cut(id, []byte(" "))
	name := path.Base(string(importPath))
	home := filepath.Join(cache, fmt.Sprintf("%s-%x", name, sha256.Sum256(id)))
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	bin := filepath.Join(home, name)
	if _, err := os.Stat(bin); err == nil {
		return bin, nil
	}

	if err := os.MkdirAll(cache, 0o755); err != nil {
		return "", err
	}
	tmp, err := os.MkdirTemp(cache, "building-")
	if err != nil {
		return "", err
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	if _, err := goTool(dir, append(append([]string{"build", "-o", filepath.Join(tmp, name)}, flags...), pkg)...); err != nil {
		return "", err
	}
	// A folder never replaces one that holds a file, so of several builders the first wins and its program stays put.
	if err := os.Rename(tmp, home); err != nil {
		if _, statErr := os.Stat(bin); statErr != nil {
			return "", err
		}
	}
	return bin, nil
}

func goTool(dir string, args ...string) ([]byte, error) {
	goBin, err := exec.LookPath("go")
	if err != nil {
		goBin = filepath.Join(runtime.GOROOT(), "bin", "go")
	}
	cmd := exec.Command(goBin, args...)
	cmd.Dir = dir
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("go %s: %w\n%s", args[0], err, stderr.Bytes())
	}
	return out, nil
}
