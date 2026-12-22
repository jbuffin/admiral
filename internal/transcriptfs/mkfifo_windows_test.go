package transcriptfs_test

import "errors"

// There are no named pipes on the file system here.
func mkfifo(string, uint32) error { return errors.ErrUnsupported }
