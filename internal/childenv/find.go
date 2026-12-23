package childenv

import "errors"

// Find is the path of the program name on env's PATH by goos's rules, on Windows then in the
// Tailscale and GitHub CLI folders under Program Files. A nil runnable reads the disk.
func Find(goos, name string, env []string, runnable func(path string) bool) (string, error) {
	return "", errors.New("childenv.Find is not written yet")
}
