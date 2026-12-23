package testexe

import (
	"os"
	"path/filepath"
	"sync"
	"testing"
)

// worktree is a checkout of a module holding one program; the tests build it and never run it.
func worktree(t *testing.T, body string) string {
	t.Helper()
	dir := t.TempDir()
	for name, text := range map[string]string{"go.mod": "module example.com/bot\n\ngo 1.24\n", "main.go": body} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestBuildSharesOneProgramBetweenWorktreesBuildingAtOnce(t *testing.T) {
	cache := t.TempDir()
	const source = "package main\n\nfunc main() {}\n"
	trees := []string{worktree(t, source), worktree(t, source), worktree(t, source)}
	bins, errs := make([]string, len(trees)), make([]error, len(trees))
	var wg sync.WaitGroup
	for i, tree := range trees {
		wg.Go(func() { bins[i], errs[i] = buildIn(cache, tree, ".") })
	}
	wg.Wait()
	for i := range trees {
		if errs[i] != nil {
			t.Fatal(errs[i])
		}
		if bins[i] != bins[0] {
			t.Errorf("worktree %d got %s, want the shared %s", i, bins[i], bins[0])
		}
	}
	left, err := os.ReadDir(cache)
	if err != nil || len(left) != 1 {
		t.Errorf("the cache holds %v (%v), want the one program's folder", left, err)
	}

	before, err := os.Stat(bins[0])
	if err != nil {
		t.Fatal(err)
	}
	again, err := buildIn(cache, trees[1], ".")
	if err != nil {
		t.Fatal(err)
	}
	if after, err := os.Stat(again); err != nil || !os.SameFile(before, after) {
		t.Errorf("a later build replaced the program (%v), want the same file reused", err)
	}
}

func TestBuildKeepsTheOldProgramWhenTheSourceChanges(t *testing.T) {
	cache := t.TempDir()
	tree := worktree(t, "package main\n\nfunc main() {}\n")
	old, err := buildIn(cache, tree, ".")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tree, "main.go"), []byte("package main\n\nfunc main() { println(1) }\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	changed, err := buildIn(cache, tree, ".")
	if err != nil {
		t.Fatal(err)
	}
	if changed == old {
		t.Error("a changed source got the old program")
	}
	for _, bin := range []string{old, changed} {
		if _, err := os.Stat(bin); err != nil {
			t.Error(err)
		}
	}
}
