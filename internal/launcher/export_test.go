package launcher

// SetHost makes l launch as on goos, on a host that has the files isFile says.
func SetHost(l *Launcher, goos string, isFile func(string) bool) {
	l.GOOS, l.isFile = goos, isFile
}
