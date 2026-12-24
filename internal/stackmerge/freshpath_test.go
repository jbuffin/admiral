package stackmerge

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/childenv/childenvtest"
	"github.com/jbuffin/admiral/internal/moor"
	"github.com/jbuffin/admiral/internal/testexe"
)

func TestAConflictCheckRunsTheGitOnTheBaseEnvironmentsPath(t *testing.T) {
	testexe.NeedPOSIXShell(t)
	fresh, own := childenvtest.SplitPath(t)
	ran := filepath.Join(t.TempDir(), "ran")
	for dir, name := range map[string]string{fresh: "fresh", own: "own"} {
		testexe.Write(t, filepath.Join(dir, "git"), "#!/bin/sh\necho "+name+" >> '"+ran+"'\nexit 1\n")
	}
	g := New(t.TempDir(), func(moor.StackCheck) string { return "https://github.com/acme/repo.git" })
	check := moor.StackCheck{Host: "github.com", Repo: "acme/repo", Head: strings.Repeat("a", 40), PR: 1, Base: "main"}
	if _, err := g.Conflicts(context.Background(), check); err == nil {
		t.Fatal("a git that always fails answered the check")
	}
	got, err := os.ReadFile(ran)
	if err != nil || strings.Contains(string(got), "own") {
		t.Errorf("ran %q, %v; want only the git on the base PATH", got, err)
	}
}
