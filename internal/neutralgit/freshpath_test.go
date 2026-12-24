package neutralgit

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/jbuffin/admiral/internal/childenv/childenvtest"
	"github.com/jbuffin/admiral/internal/testexe"
)

func TestTheNeutralGitIsTheOneOnTheBaseEnvironmentsPath(t *testing.T) {
	testexe.NeedPOSIXShell(t)
	fresh, own := childenvtest.SplitPath(t)
	for _, dir := range []string{fresh, own} {
		// Exit 1 is git config finding no driver to blank.
		testexe.Write(t, filepath.Join(dir, "git"), "#!/bin/sh\nexit 1\n")
	}
	g, err := New(context.Background(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(fresh, "git"); g.Bin != want {
		t.Errorf("Bin = %s, want %s", g.Bin, want)
	}
}
