package home

import "errors"

// guard is what keeping the home to its owner asks of the system.
type guard struct {
	owned   func(dir string) bool
	private func(dir string) (bool, error)
	set     func(dir string) error
}

func keepPrivate(dir string, g guard) error { return errors.New("not built") }
