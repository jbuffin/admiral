package hostpipe

import (
	"os"
	"path/filepath"
	"regexp"
	"testing"
)

func build(t *testing.T, content string) string {
	t.Helper()
	exe := filepath.Join(t.TempDir(), "admiral.exe")
	if err := os.WriteFile(exe, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return exe
}

func TestTheCopyIsNamedForItsVersionAndContent(t *testing.T) {
	dir := t.TempDir()
	copied, err := Prepare(dir, build(t, "one"), "v1.2.3")
	if err != nil {
		t.Fatal(err)
	}
	// sha256("one") begins 7692c3ad.
	if want := filepath.Join(dir, "host", "admiral-v1.2.3-7692c3ad.exe"); copied != want {
		t.Errorf("copy = %s, want %s", copied, want)
	}
	if got, err := os.ReadFile(copied); err != nil || string(got) != "one" {
		t.Errorf("the copy holds %q (%v)", got, err)
	}
}

func TestAGoodCopyIsNotWrittenAgain(t *testing.T) {
	dir, exe := t.TempDir(), build(t, "one")
	first, err := Prepare(dir, exe, "dev")
	if err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(first)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Prepare(dir, exe, "dev"); err != nil {
		t.Fatal(err)
	}
	if after, err := os.Stat(first); err != nil || !os.SameFile(before, after) {
		t.Errorf("the running copy was replaced (%v)", err)
	}
}

func TestACopyThatIsNotWholeIsWrittenAgain(t *testing.T) {
	dir, exe := t.TempDir(), build(t, "one")
	copied, err := Prepare(dir, exe, "dev")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(copied, []byte("o"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Prepare(dir, exe, "dev"); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(copied); err != nil || string(got) != "one" {
		t.Errorf("the copy holds %q (%v)", got, err)
	}
}

func TestOtherCopiesGoAndOtherFilesStay(t *testing.T) {
	dir := t.TempDir()
	old, err := Prepare(dir, build(t, "one"), "v1")
	if err != nil {
		t.Fatal(err)
	}
	kept := filepath.Join(dir, "host", "notes.txt")
	if err := os.WriteFile(kept, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Prepare(dir, build(t, "two"), "v2"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Errorf("the old copy is still there (%v)", err)
	}
	if _, err := os.Stat(kept); err != nil {
		t.Errorf("a file that is no copy went: %v", err)
	}
}

func TestAVersionCannotNameAPathOutsideTheFolder(t *testing.T) {
	dir := t.TempDir()
	copied, err := Prepare(dir, build(t, "one"), `v1/../..\x y`)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Dir(copied) != filepath.Join(dir, "host") || !regexp.MustCompile(`^admiral-[A-Za-z0-9._+-]+\.exe$`).MatchString(filepath.Base(copied)) {
		t.Errorf("copy = %s", copied)
	}
}
