// Tests the Copilot hook file a Windows launch gets.
package launcher

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// A bare name could find another admiral in the ship's checkout, and Copilot runs no `bash` entry on Windows.
func TestWindowsCopilotHooksRunAdmiralByFullPathForEveryEvent(t *testing.T) {
	t.Parallel()
	type file struct {
		Version int                         `json:"version"`
		Hooks   map[string][]map[string]any `json:"hooks"`
	}
	read := func(path string) (f file) {
		t.Helper()
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(raw, &f); err != nil {
			t.Fatal(err)
		}
		return f
	}
	home := filepath.Join(t.TempDir(), "admiral home")
	if err := writeBundle("windows", home); err != nil {
		t.Fatal(err)
	}
	got := read(filepath.Join(copilotPluginDir(home), "hooks.json"))
	mac := read(filepath.Join("testdata", "golden", "copilot-hooks.json"))
	if got.Version != mac.Version || len(got.Hooks) != len(mac.Hooks) {
		t.Fatalf("version %d with %d events, want the Mac's %d with %d", got.Version, len(got.Hooks), mac.Version, len(mac.Hooks))
	}
	exe := filepath.Join(home, "bin", "admiral.exe")
	for event, want := range mac.Hooks {
		entries := got.Hooks[event]
		if len(entries) != 1 {
			t.Errorf("%s has %d entries, want one", event, len(entries))
			continue
		}
		e := entries[0]
		args, _ := e["args"].([]any)
		if e["type"] != "command" || e["exec"] != exe || !slices.Equal(args, []any{"hook", event}) || e["matcher"] != want[0]["matcher"] {
			t.Errorf("%s = %v, want exec %q with args [hook %s] and matcher %v", event, e, exe, event, want[0]["matcher"])
		}
		for _, other := range []string{"bash", "powershell", "command"} {
			if _, ok := e[other]; ok {
				t.Errorf("%s has %q, which Copilot forbids beside exec", event, other)
			}
		}
	}
}
