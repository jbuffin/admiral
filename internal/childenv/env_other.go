//go:build !windows

package childenv

import "errors"

// compose never reads a block off Windows.
func freshBlock() ([]string, error) {
	return nil, errors.New("there is no environment block on this system")
}
