package home

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"

	"github.com/jbuffin/admiral/internal/pathid"
)

// Path is where the Admiral home is, whether or not it has been made.
func Path() (string, error) {
	if dir := os.Getenv("ADMIRAL_HOME"); dir != "" {
		return dir, nil
	}
	user, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("find home directory: %w", err)
	}
	return filepath.Join(user, ".admiral"), nil
}

func Resolve() (string, error) {
	dir, err := Path()
	if err != nil {
		return "", err
	}
	if err := prepare(dir); err != nil {
		return "", err
	}
	return dir, nil
}

// Private makes the folder at dir if it is missing and closes it as the home is closed. On Windows it
// refuses one that another account owns.
func Private(dir string) error { return prepare(dir) }

// ID names a data directory without giving its path away, so a command can tell whether the
// server on a port serves its directory.
func ID(dir string) string {
	// Both sides name the directory their own way (relative, through a symlink).
	if abs, err := filepath.Abs(dir); err == nil {
		dir = abs
	}
	if real, err := pathid.Resolve(dir); err == nil {
		dir = real
	}
	sum := sha256.Sum256([]byte(filepath.Clean(dir)))
	return hex.EncodeToString(sum[:8])
}
