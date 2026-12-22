//go:build !windows

package allowrules

// drivePath leaves /c/x as it is: off Windows, /c is a real folder.
func drivePath(p string) string { return p }
