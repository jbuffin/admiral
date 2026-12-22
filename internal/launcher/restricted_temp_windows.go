package launcher

import "errors"

// MakeRestrictedTemp refuses: restricted ships don't exist on Windows.
func MakeRestrictedTemp(string, string) (string, error) {
	return "", errors.New("restricted ships don't run on Windows")
}
