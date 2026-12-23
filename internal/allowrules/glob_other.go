//go:build !windows

package allowrules

// splitGlob leaves p whole: off Windows a glob segment is a name that does not exist yet, which resolves as spelled.
func splitGlob(p, _ string) (head, tail string) { return p, "" }
