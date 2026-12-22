// The scout guard reads Windows paths and follows a junction to the folder it points to.
package cli

import (
	"encoding/json"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/pathid"
)

func TestWindowsScoutRootTakesADriveLetterPath(t *testing.T) {
	if _, ok := scoutRoot(t.TempDir()); !ok {
		t.Error("scoutRoot refused a checkout, want it accepted")
	}
	if _, ok := scoutRoot(`C:\`); ok {
		t.Error("scoutRoot accepted a drive root")
	}
}

func TestWindowsScoutEditIsJudgedByWhereThePathLands(t *testing.T) {
	co, out := t.TempDir(), t.TempDir()
	into := filepath.Join(out, "into-co")
	if o, err := exec.Command("cmd", "/c", "mklink", "/J", into, co).CombinedOutput(); err != nil {
		t.Fatalf("mklink /J: %v\n%s", err, o)
	}
	root, ok := scoutRoot(co)
	if !ok {
		t.Fatal("scoutRoot refused the checkout")
	}
	for _, c := range []struct{ name, path, want string }{
		{"inside", filepath.Join(co, "a.go"), ruleScoutEdit},
		{"another case and forward slashes", strings.ToUpper(filepath.ToSlash(filepath.Join(co, "a.go"))), ruleScoutEdit},
		{"through a junction into the checkout", filepath.Join(into, "a.go"), ruleScoutEdit},
		{"outside", filepath.Join(out, "a.go"), ""},
	} {
		raw, err := json.Marshal(map[string]any{"tool_name": "Edit", "tool_input": map[string]any{"file_path": c.path}, "cwd": co})
		if err != nil {
			t.Fatal(err)
		}
		if _, rule, _ := scoutDecision(raw, root); rule != c.want {
			t.Errorf("%s: rule %q, want %q", c.name, rule, c.want)
		}
	}
}

func TestWindowsScoutShellWritesAreReadAsGitBashReadsThem(t *testing.T) {
	// The runner's temp directory can be an 8.3 name, and the guard refuses any path with a ~.
	long := func() string {
		p, err := pathid.Resolve(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	co, out := long(), long()
	root, ok := scoutRoot(co)
	if !ok {
		t.Fatal("scoutRoot refused the checkout")
	}
	bash := func(p string) string {
		return "/" + strings.ToLower(p[:1]) + filepath.ToSlash(p[2:])
	}
	for _, c := range []struct{ name, command, want string }{
		{"a Git Bash path into the checkout", "echo x > " + bash(co) + "/a.go", ruleScoutWrite},
		{"a Git Bash path outside it", "echo x > " + bash(out) + "/a.go", ""},
		{"a mount that can't be placed", "echo x > /tmp/a.go", ruleScoutWrite},
		{"above the drive root", "echo x > /c/../d/a.go", ruleScoutWrite},
		{"/dev/null", "echo x > /dev/null", ""},
		{"git -C outside, clone into the checkout", "git -C " + bash(out) + " clone https://example.test/r " + bash(co) + "/r", ruleScoutGit},
	} {
		raw, err := json.Marshal(map[string]any{"tool_name": "Bash", "tool_input": map[string]any{"command": c.command}, "cwd": co})
		if err != nil {
			t.Fatal(err)
		}
		if _, rule, _ := scoutDecision(raw, root); rule != c.want {
			t.Errorf("%s: rule %q, want %q", c.name, rule, c.want)
		}
	}
}
