package launcher

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// maxTempLink keeps Claude Code's sandbox $TMPDIR on the ship's own dir: a CLAUDE_CODE_TMPDIR much longer than this
// makes it fall back to the shared per-user temp dir.
const maxTempLink = 28

func restrictedTempDir(home, session string) string {
	return filepath.Join(home, "restricted", session+"-tmp")
}

func restrictedTempLinkFile(home, session string) string {
	return filepath.Join(home, "restricted", session+"-tmp.link")
}

// RestrictedTempEnv points Claude Code's temp dir, and so the sandbox's $TMPDIR, at the ship's temp link.
func RestrictedTempEnv(link string) map[string]string {
	return map[string]string{"CLAUDE_CODE_TMPDIR": link, "TMPDIR": link}
}

func linkRoot() string {
	if fi, err := os.Stat("/private/tmp"); err == nil && fi.IsDir() {
		return "/private/tmp"
	}
	return "/tmp"
}

// RemoveRestrictedTemp removes a ship's temp link, only while it still points at the ship's own dir, and the dir.
func RemoveRestrictedTemp(home, session string) {
	if _, _, ok := ShipFiles(home, session); !ok {
		return
	}
	// A relative home would never equal the absolute target MakeRestrictedTemp wrote into the link.
	if abs, err := filepath.Abs(home); err == nil {
		home = abs
	}
	file := restrictedTempLinkFile(home, session)
	if b, err := os.ReadFile(file); err == nil {
		link := strings.TrimSpace(string(b))
		target, _ := filepath.EvalSymlinks(restrictedTempDir(home, session))
		if got, err := os.Readlink(link); err == nil && target != "" && got == target && filepath.Dir(link) == linkRoot() {
			_ = os.Remove(link)
		}
	}
	_ = os.Remove(file)
	root, err := os.OpenRoot(home)
	if err != nil {
		return
	}
	defer root.Close()
	rel := filepath.Join("restricted", session+"-tmp")
	if realDir(root, "restricted") {
		if fi, err := root.Lstat(rel); err == nil && fi.IsDir() {
			_ = root.RemoveAll(rel)
		} else if err == nil {
			_ = root.Remove(rel)
		}
	}
}

// SweepRestrictedLinks removes the temp links a crashed Admiral left: those in the link root whose target is gone and
// was under this home's restricted dir. A link anywhere else is another Admiral's or not ours, and stays.
func SweepRestrictedLinks(home string) {
	abs, err := filepath.Abs(home)
	if err != nil {
		return
	}
	prefixes := []string{filepath.Join(abs, "restricted") + string(filepath.Separator)}
	if real, err := filepath.EvalSymlinks(abs); err == nil {
		prefixes = append(prefixes, filepath.Join(real, "restricted")+string(filepath.Separator))
	}
	root := linkRoot()
	entries, err := os.ReadDir(root)
	if err != nil {
		return
	}
	for _, e := range entries {
		if !strings.HasPrefix(e.Name(), "adm-") || e.Type()&os.ModeSymlink == 0 {
			continue
		}
		link := filepath.Join(root, e.Name())
		target, err := os.Readlink(link)
		if err != nil {
			continue
		}
		if _, err := os.Stat(target); !errors.Is(err, os.ErrNotExist) {
			continue
		}
		for _, p := range prefixes {
			if strings.HasPrefix(target, p) {
				_ = os.Remove(link)
				break
			}
		}
	}
}
