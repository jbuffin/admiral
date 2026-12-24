package cli

import (
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode"
)

// programName is a program word as the guard compares it: Windows runs C:\…\GH.EXE as gh.
func programName(goos, word string) string {
	if goos != "windows" {
		return path.Base(word)
	}
	name := strings.ToLower(lastPart(word))
	if trimmed := strings.TrimRight(name, ". "); trimmed != "" { // Windows drops these; "." is the source builtin
		name = trimmed
	}
	return strings.TrimSuffix(strings.TrimSuffix(name, ".exe"), ".com")
}

// lastPart is a Windows path's last part, with either separator.
func lastPart(word string) string { return path.Base(strings.ReplaceAll(word, `\`, "/")) }

// varName is a variable's name as the guard compares it: Windows reads an environment name in any case.
func varName(goos, name string) string {
	if goos != "windows" {
		return name
	}
	return strings.ToUpper(name)
}

// These start a second command language, or hide the command they run.
var (
	windowsShells = []string{
		"cmd", "powershell", "pwsh", "wsl", "start", "winpty", "cscript", "wscript", "mshta", "cygstart",
		"conhost", "openconsole", "mintty", "git-bash", "git-cmd", "wt", "forfiles", "wmic", "schtasks", "runas", "at",
		"busybox", "wslg", "debian", "powershell_ise",
	}
	windowsScriptExts = []string{".bat", ".cmd", ".ps1"}
	ubuntuLauncher    = regexp.MustCompile(`^ubuntu(-?\d[\d.]*)?$`) // one per installed WSL release
	shortName         = regexp.MustCompile(`~\d`)                   // an 8.3 name hides the real one
)

// otherShell reports a program, named by programName, that leads out of Git Bash.
func otherShell(goos, name string) bool {
	return goos == "windows" && (slices.Contains(windowsShells, name) || slices.Contains(windowsScriptExts, path.Ext(name)) ||
		ubuntuLauncher.MatchString(name) || shortName.MatchString(name))
}

// hiddenShell reports a program word holding an expansion whose last part is refused, or can't be read.
func hiddenShell(goos, word string) bool {
	return goos == "windows" && (hasPlaceholder(lastPart(word)) || otherShell(goos, programName(goos, word)))
}

const otherShellReason = "Autopilot ships can't start another shell, a launcher or a Windows script file, because Admiral " +
	"can't check what it runs. Run the command directly in the Bash tool (`npm`, not `npm.cmd`), and write the program's name out."

// unmappedReason names the file, so the ship knows which path to spell differently.
func unmappedReason(name string) string {
	name = strings.NewReplacer(placeholder+splitMark, "…", placeholder, "…").Replace(name)
	name = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, name)
	return "Admiral can't check the file " + name + ", because Git Bash may read a different one by that path. " +
		"Use a relative path or a C:/… path."
}

// The rules a file the guard couldn't read can cause.
var fileRules = []string{ruleShellScript, ruleGhAPIEvent, ruleGhAPISubmit, ruleGraphqlReview, ruleGraphqlMerge, rulePrBaseChange, ruleUnparsed}

func (st *guardState) reason(rule string) string {
	switch {
	case rule == ruleShellScript && st.otherShell:
		return otherShellReason
	case st.unmapped != "" && slices.Contains(fileRules, rule):
		return unmappedReason(st.unmapped)
	}
	return reasonFor(rule)
}

// unmappable reports a path Git Bash reads from its own root, which the guard would read from somewhere else.
func unmappable(goos, name string) bool {
	return goos == "windows" && (strings.HasPrefix(name, "/") || strings.HasPrefix(name, `\`))
}
