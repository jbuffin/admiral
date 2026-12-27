package auth

import "testing"

// UncheckedCallersTrusted sets what a connection nobody checked is, which depends on the OS.
func UncheckedCallersTrusted(t *testing.T, trusted bool) {
	was := uncheckedTrusted
	uncheckedTrusted = trusted
	t.Cleanup(func() { uncheckedTrusted = was })
}
