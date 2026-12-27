//go:build !windows

package home

import (
	"fmt"
	"os"
)

// prepare makes dir if it is missing and closes it to other users.
func prepare(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create %s: %w", dir, err)
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return fmt.Errorf("restrict %s: %w", dir, err)
	}
	return nil
}

// Replaceable is asked only for Windows' service.
func Replaceable(...string) ([]string, error) { return nil, nil }

// CodexRefusal is nil here: Codex runs commands as another account only on Windows.
func CodexRefusal(string) error { return nil }

// UserProfile is the user's home folder.
func UserProfile() (string, error) { return os.UserHomeDir() }
