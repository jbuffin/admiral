package codexlive

import "os"

// A file's owner cannot be read from its FileInfo here, so no socket is taken for this user's.
func ownedByUser(os.FileInfo) bool { return false }
