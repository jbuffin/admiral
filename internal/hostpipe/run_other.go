//go:build !windows

package hostpipe

import (
	"context"
	"errors"
)

// Run is for Windows: elsewhere tmux keeps the sessions.
func Run(context.Context, string, uintptr) error {
	return errors.New("admiral host runs only on Windows; here tmux keeps the sessions")
}
