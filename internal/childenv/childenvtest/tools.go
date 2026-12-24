package childenvtest

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/childenv"
	"github.com/jbuffin/admiral/internal/testexe"
)

// SplitPath gives the base environment and the process each a PATH of one empty folder, so a test
// sees which of the two a lookup reads. Not for a parallel test.
func SplitPath(t testing.TB) (fresh, own string) {
	t.Helper()
	fresh, own = t.TempDir(), t.TempDir()
	name := "PATH"
	if runtime.GOOS == "windows" {
		name = "Path"
	}
	env := slices.DeleteFunc(os.Environ(), func(kv string) bool {
		k, _, _ := strings.Cut(kv, "=")
		return childenv.SameName(k, "PATH") || strings.EqualFold(k, "ProgramFiles")
	})
	env = append(env, name+"="+fresh, "ProgramFiles="+t.TempDir())
	t.Cleanup(childenv.Use(func() []string { return slices.Clone(env) }))
	t.Setenv("PATH", own)
	return fresh, own
}

// Program puts an empty executable called name in dir, for a lookup that runs nothing.
func Program(t testing.TB, dir, name string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	p := filepath.Join(dir, name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	var err error
	if runtime.GOOS == "windows" {
		err = os.WriteFile(p, nil, 0o600)
	} else {
		err = testexe.WriteFile(p, "")
	}
	if err != nil {
		t.Fatal(err)
	}
	return p
}
