// Package procexit ends a process and waits for the kernel to report its exit.
package procexit

import (
	"errors"
	"time"
)

// Wait and End serve tmux's panes, which Windows has none of.
func Wait(int, time.Duration) bool { return false }

func End(int, time.Duration) error { return errors.ErrUnsupported }
