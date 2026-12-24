// A junction in a hand ref is judged by the folder it points to.
package ships

import (
	"os/exec"
	"path/filepath"
	"testing"
)

func TestWindowsARefThroughAJunctionIsJudgedByWhereItLands(t *testing.T) {
	checkout, shipDir := refDirs(t)
	outside := t.TempDir()
	writeRefTarget(t, filepath.Join(checkout, "brief.md"))
	writeRefTarget(t, filepath.Join(outside, "brief.md"))
	into, out := filepath.Join(t.TempDir(), "into"), filepath.Join(checkout, "out")
	for name, target := range map[string]string{into: checkout, out: outside} {
		if o, err := exec.Command("cmd", "/c", "mklink", "/J", name, target).CombinedOutput(); err != nil {
			t.Fatalf("mklink /J: %v\n%s", err, o)
		}
	}
	if _, why := checkRefPath(checkout, shipDir, filepath.Join(into, "brief.md")); why != "" {
		t.Errorf("a junction into the checkout was refused: %s", why)
	}
	if _, why := checkRefPath(checkout, shipDir, filepath.Join(out, "brief.md")); why != "the ref names a file outside the ship's checkout and its ref directory" {
		t.Errorf("a junction out of the checkout: why = %q, want it refused as outside", why)
	}
}
