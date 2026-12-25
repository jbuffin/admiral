package hostpipe

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/jbuffin/admiral/internal/savefile"
)

// Prepare puts this build's copy of exe under the home at dir, which a host runs from so that it holds no
// lock on the installed file, and removes the other copies it can.
func Prepare(dir, exe, version string) (string, error) {
	data, err := os.ReadFile(exe)
	if err != nil {
		return "", fmt.Errorf("read the executable to copy: %w", err)
	}
	folder := filepath.Join(dir, "host")
	if err := os.MkdirAll(folder, 0o700); err != nil {
		return "", err
	}
	sum := sha256.Sum256(data)
	copied := filepath.Join(folder, fmt.Sprintf("admiral-%s-%x.exe", fileWord(version), sum[:4]))
	// A copy a host runs cannot be replaced on Windows, so a whole one is left alone.
	if have, err := os.ReadFile(copied); err != nil || !bytes.Equal(have, data) {
		if err := savefile.Write(copied, data, savefile.Options{Mode: 0o700, Sync: true}); err != nil {
			return "", fmt.Errorf("copy the executable for the session host: %w", err)
		}
	}
	prune(folder, copied)
	return copied, nil
}

func fileWord(version string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("._+-", r) {
			return r
		}
		return '-'
	}, version)
}

// prune removes every copy but keep. One a host still runs does not go on Windows, and a later prune takes it.
func prune(folder, keep string) {
	copies, _ := filepath.Glob(filepath.Join(folder, "admiral-*.exe"))
	for _, c := range copies {
		if filepath.Base(c) != filepath.Base(keep) {
			_ = os.Remove(c)
		}
	}
}
