package cli

import (
	"os"
	"path/filepath"
	"testing"
)

func TestWindowsGuardReadsGhAPIFilesByTheirNativePath(t *testing.T) {
	guardOn(t, "windows")
	file := filepath.Join(t.TempDir(), "body.json")
	writeFile(t, file, `{"body":"x"}`)
	runRows(t, []guardTestCase{
		cmdRow("backslashes", `gh api repos/o/r/pulls/12/reviews --input '`+file+`'`, wantAllowed),
		cmdRow("forward slashes", `gh api repos/o/r/pulls/12/reviews --input '`+filepath.ToSlash(file)+`'`, wantAllowed),
	})
}

// A Git Bash path is not a directory under cwd, so what sits there says nothing about the file gh reads.
func TestWindowsGuardDoesNotReadADriveMountUnderCwd(t *testing.T) {
	guardOn(t, "windows")
	c := guardTestCase{tool: "Bash", input: bashInput(`gh api repos/o/r/pulls/12/reviews --input /c/body.json`),
		files: map[string]string{filepath.Join("c", "body.json"): `{"body":"x"}`}}
	err, _, _ := runGuardTest(t, c.payload(t), "1")
	checkRule(t, err, wantRuleGhApiEvent)
}

// Guard refuses every scout call here, so this asks the script reader itself.
func TestWindowsScoutScriptPathIsNotReadUnderCwd(t *testing.T) {
	guardOn(t, "windows")
	t.Setenv("HOME", "")
	cwd := t.TempDir()
	for _, dir := range []string{"c", "~"} {
		if err := os.MkdirAll(filepath.Join(cwd, dir), 0o755); err != nil {
			t.Fatal(err)
		}
		writeFile(t, filepath.Join(cwd, dir, "x.sh"), "ls\n")
	}
	for _, name := range []string{"/c/x.sh", "~/x.sh"} {
		c := scoutCheck{root: cwd, cwd: cwd, st: &scoutState{}}
		if rule := c.scriptFile(name, 0); rule != scoutWrite {
			t.Errorf("scriptFile(%q) = %q, want %q", name, rule, scoutWrite)
		}
	}
}
