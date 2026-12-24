package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/testexe"
)

func TestWindowsFleetPathInAnySpellingFindsAHarness(t *testing.T) {
	home := t.TempDir()
	testexe.SetHome(t, home)
	bin := filepath.Join(home, "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	// The lookup never runs a file, so any contents do.
	for _, name := range []string{"claude", "claude.cmd", "claude.ps1", "claude.exe"} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, key := range []string{"Path", "PATH", "path"} {
		data, err := json.Marshal(map[string]any{"version": 1, "fleets": map[string]any{"a": map[string]any{
			"name": "A", "claude": map[string]any{"env": map[string]any{key: "~/bin"}}}}})
		if err != nil {
			t.Fatal(err)
		}
		cfg, err := Parse(data)
		if err != nil {
			t.Fatal(err)
		}
		h := cfg.Fleets[0].Harnesses[0]
		got, found := h.Resolve()
		if !found || !strings.EqualFold(got, filepath.Join(bin, "claude.exe")) {
			t.Errorf("%s: Resolve = %q, %v; want claude.exe in the fleet's ~/bin", key, got, found)
		}
		// A crew boat copies Env beside the PATH it sets.
		for k := range h.Env {
			if strings.EqualFold(k, "PATH") && k != "PATH" {
				t.Errorf("%s: Env keeps the spelling %q, want PATH", key, k)
			}
		}
		paths := 0
		for _, kv := range h.Environ() {
			if k, v, _ := strings.Cut(kv, "="); strings.EqualFold(k, "PATH") {
				paths++
				if !strings.EqualFold(v, bin) {
					t.Errorf("%s: %s = %q, want %q", key, k, v, bin)
				}
			}
		}
		if paths != 1 {
			t.Errorf("%s: %d search paths in the environment, want 1", key, paths)
		}
	}
}

func TestAnExeInstalledAfterARefusedShimIsFound(t *testing.T) {
	npm, later := t.TempDir(), t.TempDir()
	write := func(path string) {
		t.Helper()
		if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(npm, "claude.cmd"))
	data, err := json.Marshal(map[string]any{"version": 1, "fleets": map[string]any{"a": map[string]any{
		"name": "A", "claude": map[string]any{"env": map[string]any{"PATH": npm + ";" + later}}}}})
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	h := cfg.Fleets[0].Harnesses[0]
	if err := h.ResolveError(); h.Found || err == nil || !strings.Contains(strings.ToLower(err.Error()), "claude.cmd") {
		t.Fatalf("only a shim: Found = %v, ResolveError = %v; want refused, naming claude.cmd", h.Found, err)
	}
	write(filepath.Join(later, "claude.exe"))
	if got, found := h.Resolve(); !found || !strings.EqualFold(got, filepath.Join(later, "claude.exe")) {
		t.Errorf("Resolve = %q, %v; want the claude.exe installed since", got, found)
	}
}
