//go:build !windows

package childproc

import "os"

// Executable is the program at path, or false when nothing there can run.
func Executable(path string) (string, bool) {
	st, err := os.Stat(path)
	return path, err == nil && st.Mode().IsRegular() && st.Mode().Perm()&0o111 != 0
}
