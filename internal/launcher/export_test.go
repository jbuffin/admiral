package launcher

import "testing"

// SetHost makes l launch as on goos, on a host that has the files isFile says.
func SetHost(l *Launcher, goos string, isFile func(string) bool) {
	l.GOOS, l.isFile = goos, isFile
}

// SetProfile stands in for the user's profile folder, which Windows reads from the token.
func SetProfile(t testing.TB, dir string) {
	was := userProfile
	t.Cleanup(func() { userProfile = was })
	userProfile = func() (string, error) { return dir, nil }
}
