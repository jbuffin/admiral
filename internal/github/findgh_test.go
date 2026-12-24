package github

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/jbuffin/admiral/internal/testexe"
)

func TestFindGhSkipsARelativePathEntry(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)
	for _, dir := range []string{"rel", "abs"} {
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		testexe.Write(t, filepath.Join(root, dir, "gh"), "#!/bin/sh\n")
	}
	abs := filepath.Join(root, "abs")
	got, err := FindGh([]string{"PATH=rel" + string(filepath.ListSeparator) + abs})
	if want := filepath.Join(abs, "gh"); err != nil || got != want {
		t.Errorf("FindGh = %q, %v; want %s", got, err, want)
	}
}
