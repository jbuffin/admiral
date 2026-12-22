// A hand ref is judged by where it is, not by how it is spelled.
package ships

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// The firmlinked data volume is a second spelling of a Mac path that no symlink explains.
func viaDataVolume(t *testing.T, p string) string {
	t.Helper()
	if runtime.GOOS != "darwin" {
		t.Skip("the data volume is a Mac's")
	}
	other := "/System/Volumes/Data" + p
	a, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	if b, err := os.Stat(other); err != nil || !os.SameFile(a, b) {
		t.Skip("no data volume spelling for", p)
	}
	return other
}

func refDirs(t *testing.T) (checkout, shipDir string) {
	t.Helper()
	for _, d := range []*string{&checkout, &shipDir} {
		real, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		*d = real
	}
	return checkout, shipDir
}

func writeRefTarget(t *testing.T, path string) string {
	t.Helper()
	if err := os.WriteFile(path, []byte("brief\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestARefInsideTheCheckoutUnderAnotherSpellingIsAccepted(t *testing.T) {
	checkout, shipDir := refDirs(t)
	brief := writeRefTarget(t, filepath.Join(checkout, "brief.md"))
	got, why := checkRefPath(checkout, shipDir, viaDataVolume(t, brief))
	if why != "" {
		t.Fatalf("refused: %s", why)
	}
	want, _ := os.Stat(brief)
	if fi, err := os.Stat(got); err != nil || !os.SameFile(fi, want) {
		t.Errorf("answered %q, want %q", got, brief)
	}
}

func TestTheRefFileUnderAnotherSpellingIsStillTheRefFile(t *testing.T) {
	checkout, shipDir := refDirs(t)
	self := writeRefTarget(t, filepath.Join(shipDir, handRefFile))
	if _, why := checkRefPath(checkout, shipDir, viaDataVolume(t, self)); why != "the ref names the ref file itself" {
		t.Errorf("why = %q, want the ref file itself refused", why)
	}
}
