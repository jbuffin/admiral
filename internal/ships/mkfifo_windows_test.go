package ships

import (
	"errors"
	"testing"
)

// There are no named pipes on the file system here.
func mkfifo(string, uint32) error { return errors.ErrUnsupported }

// needFifo skips before a test builds a rig it could not finish with.
func needFifo(t *testing.T) {
	t.Helper()
	t.Skip("no named pipes here")
}
