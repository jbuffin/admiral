//go:build !windows

package launcher

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// MakeRestrictedTemp makes a ship's own temp dir under home and a short link to it, and returns the link. The link is
// short because Claude Code only follows CLAUDE_CODE_TMPDIR into the sandbox when it is.
func MakeRestrictedTemp(home, session string) (string, error) {
	if _, _, ok := ShipFiles(home, session); !ok {
		return "", fmt.Errorf("%q is not a name a ship can have", session)
	}
	RemoveRestrictedTemp(home, session)
	dir := restrictedTempDir(home, session)
	if err := os.MkdirAll(filepath.Dir(dir), 0o700); err != nil {
		return "", err
	}
	if err := os.Mkdir(dir, 0o700); err != nil {
		return "", err
	}
	target, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", err
	}
	root := linkRoot()
	for range 10 {
		var b [4]byte
		if _, err := rand.Read(b[:]); err != nil {
			return "", err
		}
		link := filepath.Join(root, "adm-"+hex.EncodeToString(b[:]))
		if len(link) > maxTempLink {
			return "", fmt.Errorf("the temp link %s is longer than %d characters", link, maxTempLink)
		}
		// Symlink fails when the name exists and never follows what is there.
		err := os.Symlink(target, link)
		if errors.Is(err, os.ErrExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		if err := os.WriteFile(restrictedTempLinkFile(home, session), []byte(link+"\n"), 0o600); err != nil {
			_ = os.Remove(link)
			return "", err
		}
		return link, nil
	}
	return "", errors.New("could not find a free name for the ship's temp link")
}
