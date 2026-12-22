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
