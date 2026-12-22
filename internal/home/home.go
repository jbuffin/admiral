package home

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
)

func Resolve() (string, error) {
	dir := os.Getenv("ADMIRAL_HOME")
	if dir == "" {
		user, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("find home directory: %w", err)
		}
		dir = filepath.Join(user, ".admiral")
	}
	if err := prepare(dir); err != nil {
		return "", err
	}
	return dir, nil
}

// ID names a data directory without giving its path away, so a command can tell whether the
// server on a port serves its directory.
func ID(dir string) string {
	// Both sides name the directory their own way (relative, through a symlink).
	if abs, err := filepath.Abs(dir); err == nil {
		dir = abs
	}
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		dir = real
	}
	sum := sha256.Sum256([]byte(filepath.Clean(dir)))
	return hex.EncodeToString(sum[:8])
}
