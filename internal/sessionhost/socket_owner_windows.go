//go:build windows

package sessionhost

import "os"

// Windows has no tmux and no uid to compare, so no directory or socket passes as this user's.
func ownedByUser(os.FileInfo) bool { return false }
