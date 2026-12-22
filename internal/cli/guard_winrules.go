package cli

import (
	"path"
	"slices"
	"strings"
)

// programName is a program word as the guard compares it: Windows runs C:\…\GH.EXE as gh.
func programName(goos, word string) string {
	if goos != "windows" {
		return path.Base(word)
	}
	name := strings.ToLower(path.Base(strings.ReplaceAll(word, `\`, "/")))
	return strings.TrimSuffix(strings.TrimSuffix(name, ".exe"), ".com")
}

// varName is a variable's name as the guard compares it: Windows reads an environment name in any case.
func varName(goos, name string) string {
	if goos != "windows" {
		return name
	}
	return strings.ToUpper(name)
}

// These start a second command language, or hide the command they run.
var (
	windowsShells     = []string{"cmd", "powershell", "pwsh", "wsl", "start", "winpty", "cscript", "wscript", "mshta", "cygstart"}
	windowsScriptExts = []string{".bat", ".cmd", ".ps1"}
)

// otherShell reports a program, named by programName, that leads out of Git Bash.
func otherShell(goos, name string) bool {
	return goos == "windows" && (slices.Contains(windowsShells, name) || slices.Contains(windowsScriptExts, path.Ext(name)))
}

// unmappable reports a path Git Bash reads from its own root, which the guard would read from somewhere else.
func unmappable(goos, name string) bool {
	return goos == "windows" && (strings.HasPrefix(name, "/") || strings.HasPrefix(name, `\`))
}
