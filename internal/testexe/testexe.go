// Package testexe writes the executable fakes tests run.
package testexe

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// NeedPOSIXShell skips a test that runs a shell stand-in, which has no Windows form.
func NeedPOSIXShell(t testing.TB) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("needs a POSIX shell")
	}
}

// SetHome points the home directory at dir for the test: Windows reads USERPROFILE, not HOME.
func SetHome(t testing.TB, dir string) {
	t.Helper()
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir)
}

// Write writes an executable file through a child process. Written in-process, the file's write
// fd is open in this process while a parallel test forks, the fork's child inherits it until its
// own exec, and executing the file then fails on Linux with "text file busy".
func Write(t testing.TB, path, body string) {
	t.Helper()
	NeedPOSIXShell(t)
	if err := WriteFile(path, body); err != nil {
		t.Fatal(err)
	}
}

// WriteFile is Write for a caller with no test to fail, such as TestMain.
func WriteFile(path, body string) error {
	// An absolute shell and a PATH of its own, since a test may have replaced PATH with its fakes.
	cmd := exec.Command("/bin/sh", "-c", `cat > "$1" && chmod 755 "$1"`, "sh", path)
	cmd.Env = []string{"PATH=/bin:/usr/bin"}
	cmd.Stdin = strings.NewReader(body)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("write %s: %w: %s", path, err, out)
	}
	return nil
}

// ChmodDir changes the mode of a directory, where an execute bit only lets it be entered.
func ChmodDir(dir string, mode os.FileMode) error {
	info, err := os.Stat(dir)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("%s is not a directory; write an executable file with testexe.Write", dir)
	}
	return os.Chmod(dir, mode)
}

// Program is a program every platform has, for a test that only needs an executable to exist.
func Program() string {
	if runtime.GOOS == "windows" {
		return filepath.ToSlash(os.Getenv("SystemRoot")) + "/System32/where.exe"
	}
	return "/bin/sh"
}

// Abs makes the /srv paths of a fixture absolute on Windows too. A bare path comes back with
// that platform's separators; a document that holds paths keeps its forward slashes.
func Abs(s string) string {
	if runtime.GOOS != "windows" {
		return s
	}
	if strings.HasPrefix(s, "/srv/") {
		return filepath.FromSlash("C:" + s)
	}
	return strings.ReplaceAll(s, "/srv/", "C:/srv/")
}

// ModeBits reports whether file modes mean anything here: Windows keeps only read-only.
func ModeBits() bool { return runtime.GOOS != "windows" }

// NeedFileModes skips a test that takes permission away with mode bits, which Windows and root ignore.
func NeedFileModes(t testing.TB) {
	t.Helper()
	if !ModeBits() || os.Geteuid() == 0 {
		t.Skip("this system does not hold mode bits against the test user")
	}
}
