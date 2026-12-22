package repokey

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/childenv/childenvtest"
	"github.com/jbuffin/admiral/internal/testexe"
)

// fakeGit puts a git on PATH that records its environment; read runs git with env set and returns the record.
func fakeGit(t *testing.T) func(t *testing.T, env []string) []string {
	t.Helper()
	testexe.NeedPOSIXShell(t)
	bin := t.TempDir()
	out := filepath.Join(bin, "env")
	testexe.Write(t, filepath.Join(bin, "git"), "#!/bin/sh\n/usr/bin/env >'"+out+"'\n")
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	return func(t *testing.T, env []string) []string {
		t.Helper()
		for _, kv := range env {
			k, v, _ := strings.Cut(kv, "=")
			t.Setenv(k, v)
		}
		if _, err := git(bin, "status"); err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(out)
		if err != nil {
			t.Fatal(err)
		}
		return strings.Split(string(data), "\n")
	}
}

func TestGitStartsFromTheBaseEnvironment(t *testing.T) {
	read := fakeGit(t)
	childenvtest.Fresh(t)
	childenvtest.Check(t, "git", read(t, nil))
}

func TestGitDropsTheCheckoutVariablesWhateverTheirCaseOnWindows(t *testing.T) {
	read := fakeGit(t)
	childenvtest.Scrubs(t, func(env []string) []string { return read(t, env) }, "GIT_DIR", "GIT_WORK_TREE", "GIT_COMMON_DIR", "GIT_INDEX_FILE")
}
