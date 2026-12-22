package launcher

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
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
	if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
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
	home, exe := t.TempDir(), fakeAdmiral(t, "one")
	err := linkBinary("linux", home, exe, os.Link)
	// 1314 is ERROR_PRIVILEGE_NOT_HELD.
	if errors.Is(err, syscall.Errno(1314)) {
		t.Skip("needs the right to make a symlink")
	}
	if err != nil {
		t.Fatal(err)
	}
	if got, err := os.Readlink(filepath.Join(home, "bin", "admiral")); err != nil || got != exe {
		t.Errorf("bin/admiral points at %q, %v; want %s", got, err, exe)
	}
}

func TestWindowsStartLeavesTheRunningAdmiralExeAndNamesWhatItCannotInstall(t *testing.T) {
	home := t.TempDir()
	first := fakeAdmiral(t, "one")
	if err := linkBinary("windows", home, first, os.Link); err != nil {
		t.Fatal(err)
	}
	never := func(string, string) error { return syscall.Errno(17) }
	if err := linkBinary("windows", home, filepath.Join(home, "bin", "admiral.exe"), never); err != nil {
		t.Errorf("start from bin/admiral.exe itself: %v", err)
	}
	a, errA := os.Stat(first)
	b, errB := os.Stat(filepath.Join(home, "bin", "admiral.exe"))
	if errA != nil || errB != nil || !os.SameFile(a, b) {
		t.Errorf("a start from bin/admiral.exe replaced it (%v, %v)", errA, errB)
	}
	err := linkBinary("windows", home, filepath.Join(home, "gone.exe"), never)
	if err == nil || !strings.Contains(err.Error(), "admiral.exe") || !strings.Contains(err.Error(), "gone.exe") {
		t.Errorf("err = %v; want the file and the reason", err)
	}
	installed(t, home, "one")
}

func TestWindowsStartRemovesOnlyItsOwnLeftovers(t *testing.T) {
	home := t.TempDir()
	bin := filepath.Join(home, "bin")
	if err := os.MkdirAll(bin, 0o700); err != nil {
		t.Fatal(err)
	}
	ours := []string{"admiral.exe.old-0123456789abcdef", "admiral.exe.new-0123456789abcdef"}
	others := []string{"admiral.exe.old", "admiral.exe.new", "admiral.exe.old-mine", ours[0] + ".bak"}
	plant := func(names ...string) {
		t.Helper()
		for _, name := range names {
			if err := os.WriteFile(filepath.Join(bin, name), []byte("x"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	there := func(name string) bool {
		_, err := os.Stat(filepath.Join(bin, name))
		return err == nil
	}
	plant(ours...)
	plant(others...)
	never := func(string, string) error { return syscall.Errno(17) }
	if err := linkBinary("windows", home, filepath.Join(home, "gone.exe"), never); err == nil {
		t.Fatal("a missing executable was installed")
	}
	for _, name := range ours {
		if !there(name) {
			t.Errorf("%s was removed before a new binary was in place", name)
		}
	}
	exe := fakeAdmiral(t, "one")
	for _, start := range []string{"a new binary", "the same binary again"} {
		plant(ours...)
		if err := linkBinary("windows", home, exe, os.Link); err != nil {
			t.Fatal(err)
		}
		for _, name := range ours {
			if there(name) {
				t.Errorf("%s: %s is still there", start, name)
			}
		}
	}
	for _, name := range others {
		if !there(name) {
			t.Errorf("%s was removed", name)
		}
	}
}

func TestAFailedReplacementPutsTheOldBinaryBack(t *testing.T) {
	home := t.TempDir()
	if err := linkBinary("windows", home, fakeAdmiral(t, "one"), os.Link); err != nil {
		t.Fatal(err)
	}
	target := AdmiralBinary("windows", home)
	// With nothing to rename in, the old one is moved aside and then has to come back.
	if err := replaceRunning(filepath.Join(home, "bin", "missing"), target); err == nil {
		t.Fatal("replacing with a missing file succeeded")
	}
	installed(t, home, "one")
}
