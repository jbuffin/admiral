// What a plugin's manifest makes Admiral run on each platform.
package sources

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/computer"
)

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

func TestPluginCommandWindowsBlockWithoutArgsDropsTheBaseArgs(t *testing.T) {
	m, dir := loadPlugin(t, map[string]any{
		"name":    "board",
		"command": "./run.sh",
		"args":    []string{"--unix"},
		"windows": map[string]any{"command": "./run.exe"},
	})
	checkPluginCommand(t, "windows", dir, m, "run.exe", nil)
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

func TestPluginCommandWithABackslashIsStillAPATHLookupOffWindows(t *testing.T) {
	m, dir := loadPlugin(t, map[string]any{"name": "board", "command": `bin\run.exe`})
	for _, goos := range []string{"darwin", "linux"} {
		t.Run(goos, func(t *testing.T) {
			if exe, _, err := pluginCommand(goos, dir, m); err == nil {
				t.Errorf("pluginCommand(%s) runs %q, want it not found on PATH", goos, exe)
			}
		})
	}
}

func TestPluginCommandMissingFromTheWindowsBlockIsAnInvalidPlugin(t *testing.T) {
	t.Cleanup(computer.SetGOOS("windows"))
	for name, block := range map[string]string{
		"blank":         `{"command":"  ","args":[]}`,
		"args only":     `{"args":["--windows"]}`,
		"wrongly typed": `{"command":["run.exe"]}`,
	} {
		t.Run(name, func(t *testing.T) {
			home := t.TempDir()
			dir := filepath.Join(home, "plugins", "board")
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			manifest := `{"name":"board","command":"./run.sh","windows":` + block + `}`
			if err := os.WriteFile(filepath.Join(dir, "plugin.json"), []byte(manifest), 0o644); err != nil {
				t.Fatal(err)
			}
			if _, _, err := LoadManifest(home, "board"); err == nil {
				t.Errorf("LoadManifest accepted the windows block %s", block)
			}
		})
	}
}

func TestPluginCommandWithAnOddWindowsValueStillRunsTheBaseCommandOffWindows(t *testing.T) {
	for _, value := range []any{true, "foo", []any{}, map[string]any{}, map[string]any{"command": []string{"x"}}, map[string]any{"min_version": "11"}} {
		for _, goos := range []string{"darwin", "linux"} {
			t.Run(fmt.Sprintf("%s %v", goos, value), func(t *testing.T) {
				t.Cleanup(computer.SetGOOS(goos))
				m, dir := loadPlugin(t, map[string]any{"name": "board", "command": "./run.sh", "windows": value})
				checkPluginCommand(t, goos, dir, m, "run.sh", nil)
			})
		}
	}
}

func TestPluginCommandWithADriveButNoFolderIsRefusedOnWindows(t *testing.T) {
	for _, command := range []string{`C:foo.exe`, `C:bin\foo.exe`} {
		m, dir := loadPlugin(t, map[string]any{"name": "board", "command": command})
		if _, _, err := pluginCommand("windows", dir, m); err == nil || !strings.Contains(err.Error(), "full path") {
			t.Errorf("pluginCommand(windows) for %q: error %v, want one asking for the full path", command, err)
		}
	}
}

func TestPluginCommandMissingOnWindowsNamesThePluginAndTheCommand(t *testing.T) {
	t.Cleanup(computer.SetGOOS("windows"))
	for name, command := range map[string]string{
		"looked up on PATH":    "absent-tool",
		"in the plugin folder": "./absent-tool.exe",
	} {
		t.Run(name, func(t *testing.T) {
			// Not named after the plugin, so a path in the error can't stand in for the name.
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
