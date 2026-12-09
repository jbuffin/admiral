//go:build windows

package main

import "errors"

// exec is never reached on Windows, where Admiral has no Homebrew install to restart onto.
func (r *restartRequest) exec([]string) error {
	return errors.New("restart is not supported on Windows")
}
