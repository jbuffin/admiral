//go:build windows

package sessionhost

import (
	"context"
	"errors"
	"time"
)

// Windows has no process groups to signal, and no tmux to end a harness under.
func endHarness(context.Context, time.Duration, func() (pid int, dead bool, err error), func() error, string) error {
	return errors.New("sessionhost: ending a harness is not supported on Windows")
}
