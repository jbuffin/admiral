package savefile

import (
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"golang.org/x/sys/windows"
)

// rename goes through an os.Root, whose rename has POSIX semantics and so replaces a file held open with share delete.
func rename(oldpath, newpath string) error {
	root, err := os.OpenRoot(filepath.Dir(newpath))
	if err != nil {
		return err
	}
	defer root.Close()
	return root.Rename(filepath.Base(oldpath), filepath.Base(newpath))
}

// Open is os.Open that lets another program replace the file while it is open.
func Open(name string) (*os.File, error) {
	p, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return nil, &fs.PathError{Op: "open", Path: name, Err: err}
	}
	// Backup semantics lets a directory open, as os.Open does.
	h, err := windows.CreateFile(p, windows.GENERIC_READ,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL|windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return nil, &fs.PathError{Op: "open", Path: name, Err: err}
	}
	return os.NewFile(uintptr(h), name), nil
}

// OpenNonblock is Open: Windows has no FIFO in the filesystem to wait on.
func OpenNonblock(name string) (*os.File, error) { return Open(name) }

// ReadFile is os.ReadFile through Open.
func ReadFile(name string) ([]byte, error) {
	f, err := Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(f)
}
