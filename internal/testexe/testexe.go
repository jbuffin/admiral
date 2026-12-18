// Package testexe writes the executable fakes tests run.
package testexe

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
)

// Write writes an executable file through a child process. Written in-process, the file's write
// fd is open in this process while a parallel test forks, the fork's child inherits it until its
// own exec, and executing the file then fails on Linux with "text file busy".
func Write(t testing.TB, path, body string) {
	t.Helper()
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
