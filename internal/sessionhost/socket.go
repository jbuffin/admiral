package sessionhost

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
)

// maxSocketPath is what a unix socket path holds on macOS (104 with the NUL).
const maxSocketPath = 103

var fleetKey = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

// FleetSocket is where a fleet's tmux server listens; it creates nothing. A key that
// differs from another only in case, or a path too long, gets the hashed name: its dot
// is one no fleet key can produce.
func FleetSocket(home, fleet string, fleets []string) (string, error) {
	if !fleetKey.MatchString(fleet) {
		return "", fmt.Errorf("fleet key %q is not letters, digits, _ and -", fleet)
	}
	dir := filepath.Join(home, "tmux")
	lower := strings.ToLower(fleet)
	plain := filepath.Join(dir, lower+".sock")
	clash := false
	for _, other := range fleets {
		if other != fleet && strings.ToLower(other) == lower {
			clash = true
		}
	}
	if !clash && len(plain) <= maxSocketPath {
		return plain, nil
	}
	sum := sha256.Sum256([]byte(fleet))
	hashed := filepath.Join(dir, "f."+hex.EncodeToString(sum[:])[:16]+".sock")
	if len(hashed) > maxSocketPath {
		return "", fmt.Errorf("socket path %s is %d bytes, past the %d a unix socket holds", hashed, len(hashed), maxSocketPath)
	}
	return hashed, nil
}

// EnsureTmuxDir creates <home>/tmux 0700 and refuses one that is a symlink, not a directory,
// someone else's or open to group or others; it never fixes a wrong mode.
func EnsureTmuxDir(home string) (string, error) {
	dir := filepath.Join(home, "tmux")
	fi, err := os.Lstat(dir)
	if errors.Is(err, os.ErrNotExist) {
		if err = os.MkdirAll(home, 0o700); err == nil {
			if err = os.Mkdir(dir, 0o700); errors.Is(err, os.ErrExist) {
				err = nil
			}
		}
		if err == nil {
			fi, err = os.Lstat(dir)
		}
	}
	if err != nil {
		return "", err
	}
	if err := checkTmuxDir(dir, fi); err != nil {
		return "", err
	}
	return dir, nil
}

func checkTmuxDir(dir string, fi os.FileInfo) error {
	if fi.Mode()&os.ModeSymlink != 0 || !fi.IsDir() {
		return fmt.Errorf("%s is not a plain directory", dir)
	}
	if st, ok := fi.Sys().(*syscall.Stat_t); !ok || int(st.Uid) != os.Getuid() {
		return fmt.Errorf("%s is not owned by this user", dir)
	}
	if fi.Mode().Perm()&0o077 != 0 {
		return fmt.Errorf("%s has mode %o, want 0700", dir, fi.Mode().Perm())
	}
	return nil
}

// checkTmuxDirOnly is EnsureTmuxDir's check without creating or fixing anything; a missing directory is present=false.
func checkTmuxDirOnly(home string) (dir string, present bool, err error) {
	dir = filepath.Join(home, "tmux")
	fi, err := os.Lstat(dir)
	if errors.Is(err, os.ErrNotExist) {
		return dir, false, nil
	}
	if err != nil {
		return dir, false, err
	}
	return dir, true, checkTmuxDir(dir, fi)
}

// ownSocket is true for a socket file the user owns; a symlink or a plain file is not one.
func ownSocket(path string) bool {
	fi, err := os.Lstat(path)
	if err != nil || fi.Mode()&os.ModeSocket == 0 {
		return false
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	return ok && int(st.Uid) == os.Getuid()
}
