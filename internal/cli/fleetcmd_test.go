package cli

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFleetDefaultWithNoFleetsSaysSoAndPrintsNothing(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("ADMIRAL_HOME", dir)
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(`{"version":1,"fleets":{}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	var out, errb bytes.Buffer
	err := Fleet([]string{"default"}, IO{In: bytes.NewReader(nil), Out: &out, Err: &errb})
	if err == nil || out.Len() != 0 || errb.Len() != 0 {
		t.Errorf("err %v, stdout %q, stderr %q; want an error saying there are no fleets and no output", err, out.String(), errb.String())
	}
}

// linkedFolder makes a folder and a symlink to it, and an Admiral home holding one fleet that uses the folder.
func linkedFolder(t *testing.T) (folder, linked string) {
	t.Helper()
	base, home := t.TempDir(), t.TempDir()
	folder, linked = filepath.Join(base, "real"), filepath.Join(base, "linked")
	if err := os.Mkdir(folder, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(folder, linked); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ADMIRAL_HOME", home)
	cfg := fmt.Sprintf(`{"version":1,"fleets":{"work":{"name":"Work","search_roots":[%q],"claude":{"env":{"CLAUDE_CONFIG_DIR":%q}}}}}`, folder, folder)
	if err := os.WriteFile(filepath.Join(home, "config.json"), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	return folder, linked
}

func TestFleetAddRefusesAnotherSpellingOfAFleetsIdentityFolder(t *testing.T) {
	_, linked := linkedFolder(t)
	var out, errb bytes.Buffer
	err := Fleet([]string{"add", "home", "--name", "Home", "--harness", "claude", "--env", "claude=CLAUDE_CONFIG_DIR=" + linked}, IO{In: bytes.NewReader(nil), Out: &out, Err: &errb})
	if err == nil || !strings.Contains(err.Error(), "give each fleet its own") {
		t.Errorf("fleet add = %v, want it refused as a shared identity folder", err)
	}
}

func TestFleetEditRemovesASearchRootSpelledAnotherWay(t *testing.T) {
	_, linked := linkedFolder(t)
	var out, errb bytes.Buffer
	if err := Fleet([]string{"edit", "work", "--remove-search-root", linked}, IO{In: bytes.NewReader(nil), Out: &out, Err: &errb}); err != nil {
		t.Fatal(err)
	}
	cfg, err := loadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if f, _ := cfg.Fleet("work"); len(f.SearchRoots) != 0 {
		t.Errorf("search roots = %v, want the folder removed", f.SearchRoots)
	}
}
