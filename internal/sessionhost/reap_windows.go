//go:build windows

package sessionhost

import "errors"

// Windows has no tmux server to signal.
func reapServer(int) error { return errors.ErrUnsupported }
