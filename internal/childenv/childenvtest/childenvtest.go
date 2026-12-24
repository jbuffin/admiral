// Package childenvtest checks what environment a child of Admiral gets.
package childenvtest

import (
	"flag"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/childenv"
)

const (
	leftover = "SESSION_LEFTOVER" // set in the server's process only
	marker   = "FRESH_BLOCK"      // set in the base only
)

// Fresh gives children a base that lacks one of this process's variables and has one of its own.
// Set what the base must hold, such as PATH, before calling it; the test must not be parallel.
func Fresh(t *testing.T) {
	t.Helper()
	base := append(os.Environ(), marker+"=1")
	t.Setenv(leftover, "1")
	t.Cleanup(childenv.Use(func() []string { return slices.Clone(base) }))
}

// Check fails unless env was built on the base Fresh installed.
func Check(t *testing.T, child string, env []string) {
	t.Helper()
	if slices.Contains(env, leftover+"=1") {
		t.Errorf("%s inherited %s from the server's process", child, leftover)
	}
	if !slices.Contains(env, marker+"=1") {
		t.Errorf("%s did not get %s from the base environment", child, marker)
	}
}

// Recorder is a command line that runs this test binary to record its environment, and reads the record.
// The package needs a TestEnvHelper that calls RecordIfAsked.
func Recorder(t *testing.T) (argv []string, read func() []string) {
	t.Helper()
	out := filepath.Join(t.TempDir(), "env")
	self := filepath.ToSlash(os.Args[0])
	return []string{self, "-test.run=^TestEnvHelper$", "--", out}, func() []string {
		t.Helper()
		data, err := os.ReadFile(out)
		if err != nil {
			t.Fatalf("the child recorded no environment: %v", err)
		}
		return strings.Split(string(data), "\n")
	}
}

// RecordIfAsked writes this process's environment where Recorder asked; a plain test run asks for nothing.
func RecordIfAsked(t *testing.T) {
	if args := flag.Args(); len(args) == 1 {
		if err := os.WriteFile(args[0], []byte(strings.Join(os.Environ(), "\n")), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// Scrubs checks a scrub drops each name in any case on Windows, and only as spelled elsewhere.
func Scrubs(t *testing.T, scrub func(env []string) []string, names ...string) {
	t.Helper()
	for _, goos := range []string{"windows", "darwin", "linux"} {
		t.Run(goos, func(t *testing.T) {
			t.Cleanup(childenv.SetGOOS(goos))
			for _, name := range names {
				other := strings.ToLower(name)
				got := scrub([]string{name + "=exact", other + "=other", "KEEP_ME=1"})
				if slices.Contains(got, name+"=exact") {
					t.Errorf("%s survives", name)
				}
				if kept := slices.Contains(got, other+"=other"); kept != (goos != "windows") {
					t.Errorf("%s kept = %v on %s", other, kept, goos)
				}
				if !slices.Contains(got, "KEEP_ME=1") {
					t.Errorf("scrubbing %s dropped KEEP_ME", name)
				}
			}
		})
	}
}
