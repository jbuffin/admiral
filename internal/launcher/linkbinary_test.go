package launcher

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/jbuffin/admiral/internal/testexe"
)

func TestAdmiralBinaryIsNamedForThePlatform(t *testing.T) {
	for goos, name := range map[string]string{"windows": "admiral.exe", "darwin": "admiral", "linux": "admiral"} {
		if got, want := AdmiralBinary(goos, "home"), filepath.Join("home", "bin", name); got != want {
			t.Errorf("%s: %q, want %q", goos, got, want)
		}
	}
}

// fakeAdmiral writes a stand-in for Admiral's executable.
func fakeAdmiral(t *testing.T, contents string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "admiral.exe")
	if err := os.WriteFile(path, []byte(contents), 0o700); err != nil {
		t.Fatal(err)
	}
	return path
}

func installed(t *testing.T, home, want string) {
	t.Helper()
	got, err := os.ReadFile(filepath.Join(home, "bin", "admiral.exe"))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != want {
		t.Errorf("bin/admiral.exe holds %q, want %q", got, want)
	}
}

func TestWindowsStartHardLinksAdmiralExeAndFollowsANewBinary(t *testing.T) {
	home := t.TempDir()
	for _, version := range []string{"one", "two"} {
		exe := fakeAdmiral(t, version)
		if err := linkBinary("windows", home, exe, os.Link); err != nil {
			t.Fatal(err)
		}
		installed(t, home, version)
		a, errA := os.Stat(exe)
		b, errB := os.Stat(filepath.Join(home, "bin", "admiral.exe"))
		if errA != nil || errB != nil || !os.SameFile(a, b) {
			t.Errorf("%s: bin/admiral.exe is not a hard link to the executable (%v, %v)", version, errA, errB)
		}
	}
}

func TestWindowsStartCopiesAdmiralExeAcrossVolumes(t *testing.T) {
	// 17 is ERROR_NOT_SAME_DEVICE.
	otherVolume := func(oldname, newname string) error {
		return &os.LinkError{Op: "link", Old: oldname, New: newname, Err: syscall.Errno(17)}
	}
	home := t.TempDir()
	for _, version := range []string{"one", "two"} {
		if err := linkBinary("windows", home, fakeAdmiral(t, version), otherVolume); err != nil {
			t.Fatal(err)
		}
		installed(t, home, version)
	}
}

func TestStartKeepsASymlinkOffWindows(t *testing.T) {
	testexe.NeedPOSIXShell(t) // a symlink needs a privilege on Windows
	home, exe := t.TempDir(), fakeAdmiral(t, "one")
	if err := linkBinary("linux", home, exe, os.Link); err != nil {
		t.Fatal(err)
	}
	if got, err := os.Readlink(filepath.Join(home, "bin", "admiral")); err != nil || got != exe {
		t.Errorf("bin/admiral points at %q, %v; want %s", got, err, exe)
	}
}
