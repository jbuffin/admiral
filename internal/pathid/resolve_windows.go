//go:build windows

package pathid

import (
	"strings"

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

func samePlace(a, b string) bool { return strings.EqualFold(a, b) }

// identityInside has nothing to add: the final path already settled the spelling.
func identityInside(p, root string) bool { return false }
