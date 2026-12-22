// A junction is refused wherever a symlink is.
package crew

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func junction(t *testing.T, name, target string) {
	t.Helper()
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", name, target).CombinedOutput(); err != nil {
		t.Fatalf("mklink /J: %v\n%s", err, out)
	}
}

func TestWindowsAdHocDirectoryThatIsAJunctionIsRefused(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "adhoc")
	junction(t, dir, t.TempDir())
	got := resolveJSON(t, Input{Layers: map[string]string{LayerAdHoc: dir}, Run: "r1"})
	wantDiags(t, got, "warnings", []diag{d(LayerAdHoc, nil, "ad-hoc-dir-refused", nil)})
}

func TestWindowsMemoryRootThatIsAJunctionIsRefused(t *testing.T) {
	in, memory := notesWorld(t)
	link := filepath.Join(t.TempDir(), "memory")
	junction(t, link, memory)
	in.Layers["memory"] = link
	wantDiags(t, resolveJSON(t, in), "warnings", []diag{d("memory", nil, "memory-refused", nil)})
}

func TestWindowsMemberMemoryDirectoryThatIsAJunctionIsRefused(t *testing.T) {
	in, memory := notesWorld(t)
	elsewhere := filepath.Join(t.TempDir(), "elsewhere")
	if err := os.Rename(filepath.Join(memory, "implementer"), elsewhere); err != nil {
		t.Fatal(err)
	}
	junction(t, filepath.Join(memory, "implementer"), elsewhere)
	wantDiags(t, resolveJSON(t, in), "warnings", []diag{d("memory", "implementer", "memory-refused", nil)})
}
