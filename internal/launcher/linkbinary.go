package launcher

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
)

// AdmiralBinary is the file in home that runs Admiral on goos.
func AdmiralBinary(goos, home string) string {
	name := "admiral"
	if goos == "windows" {
		name += ".exe"
	}
	return filepath.Join(home, "bin", name)
}

// LinkBinary makes AdmiralBinary run exe; every start replaces it, so it follows a rebuilt or moved binary.
func LinkBinary(dir, exe string) error {
	return linkBinary(runtime.GOOS, dir, exe, os.Link)
}

// linkBinary is LinkBinary for goos; hardlink is os.Link, which Windows cannot do across volumes.
func linkBinary(goos, dir, exe string, hardlink func(oldname, newname string) error) error {
	target := AdmiralBinary(goos, dir)
	if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
		return err
	}
	tmp := target + ".new"
	if goos != "windows" {
		_ = os.Remove(tmp)
		if err := os.Symlink(exe, tmp); err != nil {
			return err
		}
		return os.Rename(tmp, target)
	}
	removeAside(filepath.Dir(target))
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	if sameFile(exe, target) {
		return nil
	}
	_ = os.Remove(tmp)
	if linkErr := hardlink(exe, tmp); linkErr != nil {
		if err := copyFile(exe, tmp); err != nil {
			_ = os.Remove(tmp)
			return fmt.Errorf("could not put Admiral at %s: hard link: %v; copy: %w", target, linkErr, err)
		}
	}
	return replaceRunning(tmp, target)
}

// asideName is what a replaced admiral.exe that may still be running is renamed to.
var asideName = regexp.MustCompile(`^admiral\.exe\.old-[0-9a-f]{16}$`)

// replaceRunning renames tmp onto target; a running program cannot be renamed onto, only moved aside.
func replaceRunning(tmp, target string) error {
	err := os.Rename(tmp, target)
	if err == nil {
		return nil
	}
	random := make([]byte, 8)
	if _, rerr := rand.Read(random); rerr != nil {
		return rerr
	}
	aside := target + ".old-" + hex.EncodeToString(random)
	if merr := os.Rename(target, aside); merr != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("could not replace %s: %w", target, errors.Join(err, merr))
	}
	if err := os.Rename(tmp, target); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("could not replace %s: %w", target, errors.Join(err, os.Rename(aside, target)))
	}
	_ = os.Remove(aside)
	return nil
}

// removeAside drops the replaced binaries that are no longer running.
func removeAside(bin string) {
	entries, err := os.ReadDir(bin)
	if err != nil {
		return
	}
	for _, e := range entries {
		if asideName.MatchString(e.Name()) {
			_ = os.Remove(filepath.Join(bin, e.Name()))
		}
	}
}

func sameFile(a, b string) bool {
	sa, errA := os.Stat(a)
	sb, errB := os.Stat(b)
	return errA == nil && errB == nil && os.SameFile(sa, sb)
}

func copyFile(from, to string) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o700)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	return errors.Join(err, out.Close())
}
