package fsguard

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
)

// junction makes a directory junction, which needs no privilege; it skips the test when it can't.
func junction(t *testing.T, target, link string) {
	t.Helper()
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", link, target).CombinedOutput(); err != nil {
		t.Skipf("cannot create a junction here: %v: %s", err, out)
	}
}

func TestOpenRefusesJunctionAtLastPart(t *testing.T) {
	for _, o := range openers(t) {
		t.Run(o.name, func(t *testing.T) {
			write(t, filepath.Join(o.dir, "real", "f.txt"), "x")
			junction(t, filepath.Join(o.dir, "real"), filepath.Join(o.dir, "jn"))
			f, err := o.open("jn", os.O_RDONLY, 0)
			refusedLink(t, f, err)
			if got := mustRead(t, filepath.Join(o.dir, "real", "f.txt")); got != "x" {
				t.Errorf("target file holds %q, want it unchanged", got)
			}
		})
	}
}

func TestOpenedFileCanBeReplaced(t *testing.T) {
	for _, o := range openers(t) {
		t.Run(o.name, func(t *testing.T) {
			write(t, filepath.Join(o.dir, "a.txt"), "old")
			write(t, filepath.Join(o.dir, "new.txt"), "new")
			f, err := o.open("a.txt", os.O_RDONLY|syscall.O_NONBLOCK, 0)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = f.Close() }()
			root, err := os.OpenRoot(o.dir)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = root.Close() }()
			if err := root.Rename("new.txt", "a.txt"); err != nil {
				t.Fatalf("replacing the open file: %v", err)
			}
			if held, err := io.ReadAll(f); err != nil || string(held) != "old" {
				t.Errorf("open handle reads %q, %v, want old", held, err)
			}
			if got := mustRead(t, filepath.Join(o.dir, "a.txt")); got != "new" {
				t.Errorf("path holds %q, want new", got)
			}
		})
	}
}

func TestOpenNoFollowInRefusesLinkInsideRootAtLastPart(t *testing.T) {
	o := openers(t)[1]
	target := filepath.Join(o.dir, "target.txt")
	write(t, target, "secret")
	symlink(t, target, filepath.Join(o.dir, "link.txt"))

	f, err := o.open("link.txt", os.O_WRONLY|os.O_TRUNC, 0)
	refusedLink(t, f, err)
	if got := mustRead(t, target); got != "secret" {
		t.Errorf("target holds %q, want it unchanged", got)
	}
	f, err = o.open("link.txt", os.O_RDONLY, 0)
	refusedLink(t, f, err)
}

func TestOpenNoFollowInRefusesDirSymlinkInsideRootAtLastPart(t *testing.T) {
	o := openers(t)[1]
	write(t, filepath.Join(o.dir, "real", "f.txt"), "x")
	symlink(t, filepath.Join(o.dir, "real"), filepath.Join(o.dir, "dl"))
	f, err := o.open("dl", os.O_RDONLY, 0)
	refusedLink(t, f, err)
}

func TestOpenNoFollowInRefusesJunctionOutOfRootAsMiddlePart(t *testing.T) {
	root, base, secret := outsideRoot(t)
	junction(t, filepath.Join(base, "outside"), filepath.Join(base, "root", "jn"))
	f, err := OpenNoFollowIn(root, filepath.Join("jn", "x"), os.O_WRONLY|os.O_TRUNC, 0)
	refused(t, f, err)
	if got := mustRead(t, secret); got != "secret" {
		t.Errorf("outside file holds %q, want it unchanged", got)
	}
}

func TestOpenNoFollowInRefusesJunctionOutOfRootAtLastPart(t *testing.T) {
	root, base, _ := outsideRoot(t)
	junction(t, filepath.Join(base, "outside"), filepath.Join(base, "root", "jn"))
	f, err := OpenNoFollowIn(root, "jn", os.O_RDONLY, 0)
	refusedLink(t, f, err)
}
