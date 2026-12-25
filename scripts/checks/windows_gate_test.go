// The Makefile's Windows cross-compile gate, run against fixture Go modules.
package checks_test

import (
	"debug/pe"
	"maps"
	"path/filepath"
	"strings"
	"testing"
)

func makeIn(t *testing.T, dir string, args ...string) result {
	t.Helper()
	return exec1(t, dir, midday, "make", append([]string{"-f", filepath.Join(repoRoot(t), "Makefile")}, args...)...)
}

// goModule has the packages the gate may name, each building everywhere.
var goModule = map[string]string{
	"go.mod":               "module fixture\n\ngo 1.25\n",
	"cmd/admiral/main.go":  "package main\n\nfunc main() {}\n",
	"cmd/admiralw/main.go": "package main\n\nfunc main() {}\n",
	"e2e/e2e.go":           "package e2e\n",
	"internal/a/a.go":      "package a\n",
}

func TestTheWindowsGatePassesAModuleThatBuilds(t *testing.T) {
	if res := makeIn(t, fixtureRepo(t, goModule), "check-windows"); res.code != 0 {
		t.Fatalf("exit %d\n%s%s", res.code, res.stdout, res.stderr)
	}
}

func TestTheWindowsGateFailsOnEveryKindOfWindowsBreak(t *testing.T) {
	const bad = "var _ int = \"broken\"\n"
	for name, c := range map[string]struct{ path, body string }{
		"amd64 only":        {"cmd/admiral/broken_windows_amd64.go", "package main\n\n" + bad},
		"arm64 only":        {"cmd/admiral/broken_windows_arm64.go", "package main\n\n" + bad},
		"release build":     {"cmd/admiral/broken.go", "//go:build windows && !e2e\n\npackage main\n\n" + bad},
		"e2e build":         {"cmd/admiral/broken.go", "//go:build windows && e2e\n\npackage main\n\n" + bad},
		"packaging tests":   {"e2e/broken_test.go", "//go:build windows && packaging\n\npackage e2e\n\n" + bad},
		"Windows-only test": {"internal/a/broken_windows_test.go", "package a\n\n" + bad},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			files := maps.Clone(goModule)
			files[c.path] = c.body
			res := makeIn(t, fixtureRepo(t, files), "check-windows")
			if out := res.stdout + res.stderr; res.code == 0 || !strings.Contains(out, filepath.Base(c.path)) {
				t.Errorf("exit %d, want a failure naming %s\n%s", res.code, c.path, out)
			}
		})
	}
}

func TestMakeCheckRunsTheWindowsGate(t *testing.T) {
	gate := makeIn(t, repoRoot(t), "-n", "check-windows")
	if gate.code != 0 {
		t.Fatalf("exit %d\n%s", gate.code, gate.stderr)
	}
	check := makeIn(t, repoRoot(t), "-n", "check")
	for _, line := range strings.Split(strings.TrimSpace(gate.stdout), "\n") {
		if !strings.Contains(check.stdout, line+"\n") {
			t.Errorf("make check does not run %q", line)
		}
	}
}

// A console subsystem would open a window at every logon.
func TestTheGateBuildsAdmiralwWithoutAConsole(t *testing.T) {
	exe := filepath.Join(t.TempDir(), "admiralw.exe")
	if res := makeIn(t, fixtureRepo(t, goModule), "check-windows", "ADMIRALW="+exe); res.code != 0 {
		t.Fatalf("exit %d\n%s%s", res.code, res.stdout, res.stderr)
	}
	f, err := pe.Open(exe)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var subsystem uint16
	switch h := f.OptionalHeader.(type) {
	case *pe.OptionalHeader64:
		subsystem = h.Subsystem
	default:
		t.Fatalf("header %T", h)
	}
	if subsystem != pe.IMAGE_SUBSYSTEM_WINDOWS_GUI {
		t.Errorf("subsystem = %d, want the GUI one", subsystem)
	}
}
