package config

// lookHarness finds exe by goos's rules; check is nil for a regular file this account can read and run.
func lookHarness(goos, exe, path, pathext string, check func(string) error) (string, error) {
	return "", nil
}

// mergeEnv lays own over base; Windows matches names without case and spells the search path PATH.
func mergeEnv(goos string, base []string, own map[string]string) []string {
	return nil
}

// ResolveError says why Resolve finds no usable executable, and is nil when it does.
func (h Harness) ResolveError() error {
	return nil
}
