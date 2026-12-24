package repokey

import (
	"path/filepath"
	"testing"

	"github.com/jbuffin/admiral/internal/childenv/childenvtest"
	"github.com/jbuffin/admiral/internal/testexe"
)

func TestGitIsTheOneOnTheBaseEnvironmentsPath(t *testing.T) {
	testexe.NeedPOSIXShell(t)
	fresh, own := childenvtest.SplitPath(t)
	testexe.Write(t, filepath.Join(fresh, "git"), "#!/bin/sh\necho fresh-branch\n")
	testexe.Write(t, filepath.Join(own, "git"), "#!/bin/sh\necho own-branch\n")
	if got := Branch(t.TempDir()); got != "fresh-branch" {
		t.Errorf("Branch = %q, want the answer of the git on the base PATH", got)
	}
}
