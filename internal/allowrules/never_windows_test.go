package allowrules

// A junction is the folder it points to, so it can't hide Admiral's home from the never list.

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestWindowsAJunctionIntoTheHomeIsSeenAsTheHome(t *testing.T) {
	dir := t.TempDir()
	home, junction := filepath.Join(dir, "adm"), filepath.Join(dir, "junction")
	for _, d := range []string{"inbox", "reports"} {
		if err := os.MkdirAll(filepath.Join(home, d), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", junction, home).CombinedOutput(); err != nil {
		t.Fatalf("cannot create a junction: %v: %s", err, out)
	}
	propose := func(path string) ([]Candidate, []Refusal) {
		return Candidates([]Prompt{claude("alpha", "1", "Bash", "mytool '"+path+"'")}, nil, home)
	}
	for _, p := range []string{
		filepath.Join(junction, "inbox", "_admiral", "p.json"),
		filepath.Join(junction, "reports", "beta.json"),
		filepath.Join(junction, "reports", "alpha.json"),
		filepath.Join(home, "reports", "beta.json"),
		filepath.Join(home, "inbox", "*", "x.json"),
		filepath.Join(home, "inbox", "_ADMIRAL", "x.json"),
	} {
		if got, refused := propose(p); len(got) != 0 || len(refused) != 1 {
			t.Errorf("%s: candidates %v, refusals %+v, want it refused", p, got, refused)
		}
	}
	for _, p := range []string{
		filepath.Join(home, "reports", "alpha.json"),
		filepath.Join(home, "inbox", "alpha", "note.md"),
		filepath.Join(dir, "elsewhere", "note.md"),
	} {
		if got, refused := propose(p); len(got) != 1 {
			t.Errorf("%s: candidates %v, refusals %+v, want it proposed", p, got, refused)
		}
	}
}

// A junction outside the home can be pointed elsewhere, so a write rule through it answers nothing.
func TestWindowsAWriteRuleThroughAJunctionIsNotTheShipsOwn(t *testing.T) {
	dir := t.TempDir()
	home, junction := filepath.Join(dir, "adm"), filepath.Join(dir, "junction")
	if err := os.MkdirAll(filepath.Join(home, "reports"), 0o700); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", junction, home).CombinedOutput(); err != nil {
		t.Fatalf("cannot create a junction: %v: %s", err, out)
	}
	for file, want := range map[string]bool{
		filepath.Join(home, "reports", "alpha.json"):     true,
		filepath.Join(junction, "reports", "alpha.json"): false,
		filepath.Join(junction, "reports", "beta.json"):  false,
	} {
		p := writePrompt("write("+file+")", file)
		if _, ok := matchIn(t, p, home, "alpha"); ok != want {
			t.Errorf("%s: matched %v, want %v", file, ok, want)
		}
	}
}
