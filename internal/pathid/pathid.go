// Package pathid answers "same place" and "inside" for filesystem paths.
package pathid

import "errors"

var errNotImplemented = errors.New("pathid: not implemented")

// Resolve returns the path's real spelling, adding what does not exist yet below its deepest existing parent.
func Resolve(p string) (string, error) { return "", errNotImplemented }

// Same reports whether a and b name the same place.
func Same(a, b string) (bool, error) { return false, errNotImplemented }

// Inside reports whether p is root or below it.
func Inside(p, root string) (bool, error) { return false, errNotImplemented }
