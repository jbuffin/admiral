package cli

import (
	"os"
	"strings"

	"github.com/jbuffin/admiral/internal/config"
)

// stringShell runs a string command with -c: sh, and on Windows Git Bash, or nothing without it.
func stringShell() (string, bool) {
	if hostGOOS != "windows" {
		return "sh", true
	}
	return config.FindGitBash(hostGOOS, os.Getenv, hostIsFile)
}

// msysArg quotes one argument of a Windows command line for Git Bash's MSYS runtime,
// which, unlike a native program, reads two backslashes inside quotes as one.
func msysArg(arg string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(arg) + `"`
}
