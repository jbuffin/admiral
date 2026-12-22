// What a plugin's manifest makes Admiral run on each platform.
package sources

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/computer"
)

// The folder is deliberately not named after the plugin, so a path in an error can't stand in for the name.
func loadPlugin(t *testing.T, manifest map[string]any) (Manifest, string) {
	t.Helper()
	home := t.TempDir()
	name := manifest["name"].(string)
	dir := filepath.Join(home, "plugins", name)
	data, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "plugin.json"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	m, dir, err := LoadManifest(home, name)
	if err != nil {
		t.Fatal(err)
	}
	return m, dir
}

func slashed(path string) string { return strings.ReplaceAll(path, `\`, "/") }

func checkPluginCommand(t *testing.T, goos, dir string, m Manifest, wantExe string, wantArgs []string) {
	t.Helper()
	exe, args, err := pluginCommand(goos, dir, m)
	if err != nil {
		t.Fatalf("pluginCommand(%s): %v", goos, err)
	}
	if want := slashed(dir) + "/" + wantExe; slashed(exe) != want {
		t.Errorf("pluginCommand(%s) runs %q, want %q", goos, exe, want)
	}
	if !slices.Equal(args, wantArgs) {
		t.Errorf("pluginCommand(%s) args = %q, want %q", goos, args, wantArgs)
	}
}

func TestPluginCommandTakesTheWindowsBlockOnlyOnWindows(t *testing.T) {
	m, dir := loadPlugin(t, map[string]any{
		"name":    "board",
		"command": "./run.sh",
		"args":    []string{"--unix"},
		"windows": map[string]any{"command": "win/run.exe", "args": []string{"--windows", "two words"}},
	})
	for _, c := range []struct {
		goos, exe string
		args      []string
	}{
		{"windows", "win/run.exe", []string{"--windows", "two words"}},
		{"darwin", "run.sh", []string{"--unix"}},
		{"linux", "run.sh", []string{"--unix"}},
	} {
		t.Run(c.goos, func(t *testing.T) { checkPluginCommand(t, c.goos, dir, m, c.exe, c.args) })
	}
}

func TestPluginCommandWithoutAWindowsBlockRunsTheBaseCommandEverywhere(t *testing.T) {
	m, dir := loadPlugin(t, map[string]any{"name": "board", "command": "./run.sh", "args": []string{"--one"}})
	for _, goos := range []string{"windows", "darwin", "linux"} {
		t.Run(goos, func(t *testing.T) { checkPluginCommand(t, goos, dir, m, "run.sh", []string{"--one"}) })
	}
}

func TestPluginCommandWithABackslashIsInThePluginFolderOnWindows(t *testing.T) {
	for name, manifest := range map[string]map[string]any{
		"base command":  {"name": "board", "command": `bin\run.exe`},
		"windows block": {"name": "board", "command": "./run.sh", "windows": map[string]any{"command": `bin\run.exe`, "args": []string{}}},
	} {
		t.Run(name, func(t *testing.T) {
			m, dir := loadPlugin(t, manifest)
			checkPluginCommand(t, "windows", dir, m, "bin/run.exe", nil)
		})
	}
}

func TestPluginCommandBlankInTheWindowsBlockIsAnInvalidPlugin(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, "plugins", "board")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	manifest := `{"name":"board","command":"./run.sh","windows":{"command":"  ","args":[]}}`
	if err := os.WriteFile(filepath.Join(dir, "plugin.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := LoadManifest(home, "board"); err == nil {
		t.Error("LoadManifest accepted a blank windows command")
	}
}

func TestPluginCommandMissingOnWindowsNamesThePluginAndTheCommand(t *testing.T) {
	t.Cleanup(computer.SetGOOS("windows"))
	for name, command := range map[string]string{
		"looked up on PATH":    "absent-tool",
		"in the plugin folder": "./absent-tool.exe",
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			p, err := startProc("work-source", Manifest{Name: "kanban-plugin", Command: command}, dir, os.Environ(), nil)
			if err == nil {
				p.kill()
				t.Fatal("a missing command started")
			}
			for _, want := range []string{"kanban-plugin", "absent-tool"} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error %q does not name %q", err, want)
				}
			}
		})
	}
}
