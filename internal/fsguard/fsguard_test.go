package fsguard

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

type opener struct {
	name string
	dir  string
	open func(rel string, flag int, perm os.FileMode) (*os.File, error)
}

// openers returns both no-follow opens, each rooted at its own temp directory.
func openers(t *testing.T) []opener {
	t.Helper()
	plain := t.TempDir()
	inRoot := t.TempDir()
	root, err := os.OpenRoot(inRoot)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = root.Close() })
	return []opener{
		{"OpenNoFollow", plain, func(rel string, flag int, perm os.FileMode) (*os.File, error) {
			return OpenNoFollow(filepath.Join(plain, rel), flag, perm)
		}},
		{"OpenNoFollowIn", inRoot, func(rel string, flag int, perm os.FileMode) (*os.File, error) {
			return OpenNoFollowIn(root, rel, flag, perm)
		}},
	}
}

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func mustRead(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func symlink(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("cannot create a symlink here: %v", err)
	}
}

// refusedLink checks a refusal of a link at the last part: no handle, and an error callers can tell apart.
func refusedLink(t *testing.T, f *os.File, err error) {
	t.Helper()
	if f != nil {
		_ = f.Close()
		t.Fatal("a link was opened")
	}
	var pe *os.PathError
	if !errors.As(err, &pe) {
		t.Fatalf("err = %v (%T), want *os.PathError", err, err)
	}
	if !errors.Is(err, syscall.ELOOP) {
		t.Errorf("err = %v, want ELOOP", err)
	}
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, errors.ErrUnsupported) {
		t.Errorf("err = %v, must not read as not-found or unsupported", err)
	}
}

// refused checks an escape refusal: it only has to fail and hand back nothing.
func refused(t *testing.T, f *os.File, err error) {
	t.Helper()
	if f != nil {
		_ = f.Close()
		t.Fatal("a name outside the root was opened")
	}
	if err == nil {
		t.Fatal("err = nil, want a refusal")
	}
	if errors.Is(err, errors.ErrUnsupported) {
		t.Fatalf("err = %v, want a refusal that is not ErrUnsupported", err)
	}
}

func TestOpenRegularFile(t *testing.T) {
	for _, o := range openers(t) {
		t.Run(o.name+"/read", func(t *testing.T) {
			write(t, filepath.Join(o.dir, "a.txt"), "hello")
			f, err := o.open("a.txt", os.O_RDONLY, 0)
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			b := make([]byte, 16)
			n, _ := f.Read(b)
			if got := string(b[:n]); got != "hello" {
				t.Errorf("read %q, want hello", got)
			}
		})
		t.Run(o.name+"/write", func(t *testing.T) {
			write(t, filepath.Join(o.dir, "w.txt"), "old")
			f, err := o.open("w.txt", os.O_WRONLY|os.O_TRUNC, 0)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := f.WriteString("new"); err != nil {
				t.Fatal(err)
			}
			if err := f.Close(); err != nil {
				t.Fatal(err)
			}
			if got := mustRead(t, filepath.Join(o.dir, "w.txt")); got != "new" {
				t.Errorf("file holds %q, want new", got)
			}
		})
		t.Run(o.name+"/in a subdirectory", func(t *testing.T) {
			write(t, filepath.Join(o.dir, "sub", "b.txt"), "deep")
			f, err := o.open(filepath.Join("sub", "b.txt"), os.O_RDONLY, 0)
			if err != nil {
				t.Fatal(err)
			}
			_ = f.Close()
		})
		t.Run(o.name+"/create exclusive", func(t *testing.T) {
			f, err := o.open("new.txt", os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := f.WriteString("made"); err != nil {
				t.Fatal(err)
			}
			if err := f.Close(); err != nil {
				t.Fatal(err)
			}
			if got := mustRead(t, filepath.Join(o.dir, "new.txt")); got != "made" {
				t.Errorf("file holds %q, want made", got)
			}
		})
		t.Run(o.name+"/create exclusive over a file", func(t *testing.T) {
			write(t, filepath.Join(o.dir, "there.txt"), "keep")
			f, err := o.open("there.txt", os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
			if f != nil {
				_ = f.Close()
				t.Fatal("an existing file was opened for exclusive create")
			}
			if !errors.Is(err, fs.ErrExist) {
				t.Errorf("err = %v, want fs.ErrExist", err)
			}
			if got := mustRead(t, filepath.Join(o.dir, "there.txt")); got != "keep" {
				t.Errorf("file holds %q, want keep", got)
			}
		})
		t.Run(o.name+"/missing file", func(t *testing.T) {
			f, err := o.open("nope.txt", os.O_RDONLY, 0)
			if f != nil {
				_ = f.Close()
			}
			if !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("err = %v, want fs.ErrNotExist", err)
			}
		})
	}
}

func TestOpenNoFollowRefusesFileSymlinkAtLastPart(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "target.txt")
	write(t, target, "secret")
	link := filepath.Join(dir, "link.txt")
	symlink(t, target, link)

	f, err := OpenNoFollow(link, os.O_WRONLY|os.O_TRUNC, 0)
	refusedLink(t, f, err)
	if got := mustRead(t, target); got != "secret" {
		t.Errorf("target holds %q, want it unchanged", got)
	}
	f, err = OpenNoFollow(link, os.O_RDONLY, 0)
	refusedLink(t, f, err)
}

func TestOpenNoFollowCreateExclusiveOverLinkCreatesNothing(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "absent.txt")
	link := filepath.Join(dir, "dangling")
	symlink(t, target, link)

	f, err := OpenNoFollow(link, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if f != nil {
		_ = f.Close()
		t.Fatal("a link was opened for exclusive create")
	}
	if !errors.Is(err, fs.ErrExist) {
		t.Errorf("err = %v, want fs.ErrExist", err)
	}
	if _, err := os.Lstat(target); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the link's target was created: %v", err)
	}
}

// outsideRoot returns a root over dir/root and a file beside it that no open may touch.
func outsideRoot(t *testing.T) (root *os.Root, base, secret string) {
	t.Helper()
	base = t.TempDir()
	if err := os.Mkdir(filepath.Join(base, "root"), 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(base, "root", "inside.txt"), "in")
	secret = filepath.Join(base, "outside", "x")
	write(t, secret, "secret")
	root, err := os.OpenRoot(filepath.Join(base, "root"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = root.Close() })
	// A name that opens means the refusal below isn't just a blanket failure.
	f, err := OpenNoFollowIn(root, "inside.txt", os.O_RDONLY, 0)
	if err != nil {
		t.Fatalf("a regular file inside the root: %v", err)
	}
	_ = f.Close()
	return root, base, secret
}

func TestOpenNoFollowInRefusesParentName(t *testing.T) {
	root, _, secret := outsideRoot(t)
	f, err := OpenNoFollowIn(root, filepath.Join("..", "outside", "x"), os.O_WRONLY|os.O_TRUNC, 0)
	refused(t, f, err)
	if got := mustRead(t, secret); got != "secret" {
		t.Errorf("outside file holds %q, want it unchanged", got)
	}
}

func TestOpenNoFollowInRefusesFileLinkOutOfRoot(t *testing.T) {
	root, base, secret := outsideRoot(t)
	symlink(t, secret, filepath.Join(base, "root", "out.txt"))
	f, err := OpenNoFollowIn(root, "out.txt", os.O_WRONLY|os.O_TRUNC, 0)
	refused(t, f, err)
	if got := mustRead(t, secret); got != "secret" {
		t.Errorf("outside file holds %q, want it unchanged", got)
	}
}

func TestOpenNoFollowInRefusesDirLinkOutOfRootAsMiddlePart(t *testing.T) {
	root, base, secret := outsideRoot(t)
	symlink(t, filepath.Join(base, "outside"), filepath.Join(base, "root", "dir"))
	f, err := OpenNoFollowIn(root, filepath.Join("dir", "x"), os.O_WRONLY|os.O_TRUNC, 0)
	refused(t, f, err)
	if got := mustRead(t, secret); got != "secret" {
		t.Errorf("outside file holds %q, want it unchanged", got)
	}
}

func lockedFiles(t *testing.T) (first, second *os.File) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "lock")
	first, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = first.Close() })
	second, err = os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = second.Close() })
	return first, second
}

func mustTry(t *testing.T, f *os.File, want bool, why string) {
	t.Helper()
	got, err := tryLock(f)
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Fatalf("lock free = %v, want %v (%s)", got, want, why)
	}
}

func TestLockBlocksSecondHolder(t *testing.T) {
	for _, how := range []string{"unlock", "close"} {
		t.Run(how, func(t *testing.T) {
			first, second := lockedFiles(t)
			unlock, err := Lock(first)
			if err != nil {
				t.Fatal(err)
			}
			mustTry(t, second, false, "first holds it")

			got := make(chan error, 1)
			go func() {
				release, err := Lock(second)
				if err == nil {
					release()
				}
				got <- err
			}()

			if how == "unlock" {
				unlock()
			} else if err := first.Close(); err != nil {
				t.Fatal(err)
			}
			if err := <-got; err != nil {
				t.Fatalf("second Lock: %v", err)
			}
			mustTry(t, second, true, "second released it")
		})
	}
}
