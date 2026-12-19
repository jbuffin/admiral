// Package computer names the machine Admiral runs on the way its owner would, for text the engineer reads.
package computer

import "runtime"

// Noun is "Mac", "PC" or "computer" for a GOOS.
func Noun(goos string) string {
	switch goos {
	case "darwin":
		return "Mac"
	case "windows":
		return "PC"
	}
	return "computer"
}

// This is "this Mac", "this PC" or "this computer".
func This(goos string) string { return "this " + Noun(goos) }

// The is "the Mac", "the PC" or "the computer".
func The(goos string) string { return "the " + Noun(goos) }

var goos = runtime.GOOS

// GOOS is the platform the text is written for: the running one, unless a test pinned another.
func GOOS() string { return goos }

// SetGOOS makes the text read as another platform's, and returns the undo. Only tests call it.
func SetGOOS(next string) (restore func()) {
	prev := goos
	goos = next
	return func() { goos = prev }
}

// Here is This for the machine running now.
func Here() string { return This(goos) }

// InstallCommand is the shell command that installs a tool, or "" where Admiral does not know the machine's package manager.
func InstallCommand(goos, brewFormula string) string {
	if goos == "darwin" {
		return "brew install " + brewFormula
	}
	return ""
}

// InstallHint is "Install <what> (<command or docs link>)" for the platform.
func InstallHint(goos, what, brewFormula, docs string) string {
	if cmd := InstallCommand(goos, brewFormula); cmd != "" {
		return "Install " + what + " (" + cmd + ")"
	}
	return "Install " + what + " (" + docs + ")"
}

// Local is Noun for the machine running now.
func Local() string { return Noun(goos) }

// Cap upcases the first letter of a phrase such as "this Mac".
func Cap(s string) string {
	if s == "" {
		return s
	}
	return string(s[0]-('a'-'A')) + s[1:]
}
