package pathid_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"

	"github.com/jbuffin/admiral/internal/pathid"
)

func TestWindowsSameIgnoresCaseAndSlashDirection(t *testing.T) {
	dir := mkdir(t, realDir(t), "Mixed", "Case")
	for name, other := range map[string]string{
		"upper case":      strings.ToUpper(dir),
		"lower case":      strings.ToLower(dir),
		"forward slashes": filepath.ToSlash(dir),
		"verbatim":        `\\?\` + dir,
	} {
		if got, err := pathid.Same(dir, other); err != nil || !got {
			t.Errorf("%s: Same(%q, %q) = %v, %v; want true, nil", name, dir, other, got, err)
		}
		if got, err := pathid.Inside(filepath.Join(other, "f.txt"), dir); err != nil || !got {
			t.Errorf("%s: Inside a child of %q = %v, %v; want true, nil", name, other, got, err)
		}
	}
}

func TestWindowsResolveReturnsTheOnDiskCaseAndAnUpperCaseDrive(t *testing.T) {
	dir := mkdir(t, realDir(t), "OnDisk")
	got, err := pathid.Resolve(strings.ToLower(dir))
	if err != nil {
		t.Fatal(err)
	}
	if want, _ := pathid.Resolve(dir); got != want {
		t.Errorf("Resolve(lower case) = %q, want the on-disk spelling %q", got, want)
	}
	if vol := filepath.VolumeName(got); vol != strings.ToUpper(vol) {
		t.Errorf("Resolve = %q, want an upper-case drive", got)
	}
}

func TestWindowsResolveExpandsAnEightDotThreeName(t *testing.T) {
	dir := mkdir(t, realDir(t), "A Long Directory Name")
	long, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		t.Fatal(err)
	}
	buf := make([]uint16, windows.MAX_PATH)
	n, err := windows.GetShortPathName(long, &buf[0], uint32(len(buf)))
	if err != nil || n == 0 || int(n) > len(buf) {
		t.Skipf("no short name for %q: %v", dir, err)
	}
	short := windows.UTF16ToString(buf[:n])
	if strings.EqualFold(short, dir) {
		t.Skip("the volume has 8.3 names off")
	}
	if got, err := pathid.Same(short, dir); err != nil || !got {
		t.Errorf("Same(%q, %q) = %v, %v; want true, nil", short, dir, got, err)
	}
	if got, err := pathid.Inside(filepath.Join(short, "f.txt"), dir); err != nil || !got {
		t.Errorf("Inside(a child of %q, %q) = %v, %v; want true, nil", short, dir, got, err)
	}
}

func TestWindowsResolveFollowsAJunction(t *testing.T) {
	dir := realDir(t)
	target := mkdir(t, dir, "target")
	junction := filepath.Join(dir, "junction")
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", junction, target).CombinedOutput(); err != nil {
		t.Skipf("cannot create a junction: %v: %s", err, out)
	}
	if got, err := pathid.Same(junction, target); err != nil || !got {
		t.Errorf("Same(%q, %q) = %v, %v; want true, nil", junction, target, got, err)
	}
	if got, err := pathid.Inside(filepath.Join(junction, "new.txt"), target); err != nil || !got {
		t.Errorf("Inside(a child through the junction, %q) = %v, %v; want true, nil", target, got, err)
	}
}

func TestWindowsResolveKeepsTheRestBelowTheDeepestExistingParent(t *testing.T) {
	dir := realDir(t)
	got, err := pathid.Resolve(filepath.Join(strings.ToUpper(dir), "missing", "f.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(dir, "missing", "f.txt"); !strings.EqualFold(got, want) {
		t.Errorf("Resolve = %q, want %q", got, want)
	}
}

func TestWindowsInsideAtADriveRootReturns(t *testing.T) {
	dir := realDir(t)
	root := filepath.VolumeName(dir) + `\`
	if got, err := pathid.Inside(dir, root); err != nil || !got {
		t.Errorf("Inside(%q, %q) = %v, %v; want true, nil", dir, root, got, err)
	}
	if got, err := pathid.Inside(root, dir); err != nil || got {
		t.Errorf("Inside(%q, %q) = %v, %v; want false, nil", root, dir, got, err)
	}
	if got, err := pathid.Inside(`C:\`, `C:\`); err != nil || !got {
		t.Errorf(`Inside(C:\, C:\) = %v, %v; want true, nil`, got, err)
	}
}

func TestWindowsResolveRefusesAnUnmappedDrive(t *testing.T) {
	mask, err := windows.GetLogicalDrives()
	if err != nil {
		t.Fatal(err)
	}
	for l := 'Z'; l >= 'A'; l-- {
		if mask&(1<<uint(l-'A')) != 0 {
			continue
		}
		p := string(l) + `:\x\y`
		if got, err := pathid.Resolve(p); err == nil {
			t.Errorf("Resolve(%q) = %q, nil; want an error", p, got)
		}
		if got, err := pathid.Inside(p, p); got || err == nil {
			t.Errorf("Inside(%q, %q) = %v, %v; want false and an error", p, p, got, err)
		}
		return
	}
	t.Skip("every drive letter is mapped")
}

func TestWindowsInsideNeverCallsAStreamNameOutside(t *testing.T) {
	root := t.TempDir()
	got, err := pathid.Inside(root+`\f.txt::$DATA`, root)
	if err == nil && !got {
		t.Errorf(`Inside(root\f.txt::$DATA, root) = false, nil; want an error or true`)
	}
}

func TestWindowsSameIsTrueThroughAHardLink(t *testing.T) {
	root := t.TempDir()
	file, other, apart := filepath.Join(root, "f.txt"), filepath.Join(root, "g.txt"), filepath.Join(root, "h.txt")
	for _, f := range []string{file, apart} {
		if err := os.WriteFile(f, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Link(file, other); err != nil {
		t.Fatal(err)
	}
	if same, err := pathid.Same(file, other); err != nil || !same {
		t.Errorf("Same(file, hard link) = %v, %v, want true", same, err)
	}
	if same, err := pathid.Same(file, apart); err != nil || same {
		t.Errorf("Same(two files with equal content) = %v, %v, want false", same, err)
	}
}
