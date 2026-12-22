// The scout guard reads Windows paths and follows a junction to the folder it points to.
package cli

import (
	"encoding/json"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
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
