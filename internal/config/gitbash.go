package config

// FindGitBash is Git Bash's bash.exe on goos; getenv and isFile are the machine it looks at.
func FindGitBash(goos string, getenv func(string) string, isFile func(string) bool) (string, bool) {
	return "", false
}
