//go:build windows

package pathid

import (
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

// resolveExisting reads the final path through an open handle, which follows links, junctions and 8.3 names.
func resolveExisting(p string) (string, error) {
	name, err := windows.UTF16PtrFromString(p)
	if err != nil {
		return "", err
	}
	// Backup semantics lets CreateFile open a directory.
	h, err := windows.CreateFile(name, 0, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return "", err
	}
	defer windows.CloseHandle(h)
	buf := make([]uint16, windows.MAX_PATH)
	for {
		n, err := windows.GetFinalPathNameByHandle(h, &buf[0], uint32(len(buf)), 0)
		if err != nil {
			return "", err
		}
		if int(n) > len(buf) {
			buf = make([]uint16, n)
			continue
		}
		return stripVerbatim(windows.UTF16ToString(buf[:n])), nil
	}
}

func stripVerbatim(p string) string {
	switch {
	case strings.HasPrefix(p, `\\?\UNC\`):
		return `\\` + p[len(`\\?\UNC\`):]
	case strings.HasPrefix(p, `\\?\`):
		return p[len(`\\?\`):]
	}
	return p
}

func samePlace(a, b string) bool {
	ai, okA := identityOf(a)
	bi, okB := identityOf(b)
	if okA && okB {
		return ai == bi
	}
	// A path that does not exist, or whose identity can't be read, is left to the resolved spelling.
	return strings.EqualFold(a, b)
}

// fileIDInfo is FILE_ID_INFO: the volume serial number and the 128-bit file ID.
type fileIDInfo struct {
	volume uint64
	id     [16]byte
}

func identityOf(p string) (fileIDInfo, bool) {
	var info fileIDInfo
	name, err := windows.UTF16PtrFromString(p)
	if err != nil {
		return info, false
	}
	h, err := windows.CreateFile(name, 0, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return info, false
	}
	defer windows.CloseHandle(h)
	err = windows.GetFileInformationByHandleEx(h, windows.FileIdInfo, (*byte)(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info)))
	return info, err == nil
}

// identityInside has nothing to add: the final path already settled the spelling.
func identityInside(p, root string) bool { return false }
