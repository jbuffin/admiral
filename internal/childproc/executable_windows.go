package childproc

import "os/exec"

// Executable is the program at path, or false when nothing there can run. Windows has no
// execute bit: the extension decides, and a path without one takes those of PATHEXT.
func Executable(path string) (string, bool) {
	found, err := exec.LookPath(path)
	if err != nil {
		return path, false
	}
	return found, true
}
