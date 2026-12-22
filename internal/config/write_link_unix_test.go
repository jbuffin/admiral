//go:build !windows

// A config write through a config.json that is a link, as dotfile managers leave it.
package config_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/jbuffin/admiral/internal/config"
)

func TestAWriteThroughALinkedConfigKeepsTheLinkAndTheFilesMode(t *testing.T) {
	dir, dotfiles := t.TempDir(), t.TempDir()
	target := writeFile(t, dotfiles, richConfig)
	if err := os.Chmod(target, 0o640); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, config.FileName)
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	if err := config.SetShipCaps(dir, 7, 3); err != nil {
		t.Fatalf("SetShipCaps: %v", err)
	}
	if info, err := os.Lstat(link); err != nil {
		t.Error(err)
	} else if info.Mode()&os.ModeSymlink == 0 {
		t.Errorf("config.json = %v, want still a link", info.Mode())
	}
	if info, err := os.Stat(target); err != nil {
		t.Error(err)
	} else if info.Mode().Perm() != 0o640 {
		t.Errorf("target mode = %v, want 0640", info.Mode())
	}
	if got := string(decode(t, target)["max_ships"]); got != "7" {
		t.Errorf("max_ships in the target = %q, want 7", got)
	}
}
