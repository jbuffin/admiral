package update

import (
	"os"
	"strings"
)

const (
	// Not the latest release's download: that release may carry no Windows file.
	installPS1       = "https://raw.githubusercontent.com/jbuffin/admiral/main/packaging/install.ps1"
	windowsRebuilt   = "Windows can't replace a running program: stop Admiral before you build, then start it again."
	windowsElsewhere = "Stop this Admiral, then start the newly installed one. If Admiral runs as a service, run this in PowerShell instead: " +
		`& "$env:LOCALAPPDATA\Programs\Admiral\bin\admiral.exe" service install`
	wingetPackages = `\winget\packages\`
	runInstallPS1  = "irm " + installPS1 + " | iex"
)

// quoteWindows single-quotes s for PowerShell, which also takes the curly single quotes as quotes.
func quoteWindows(s string) string {
	for _, q := range []string{"'", "\u2018", "\u2019", "\u201a", "\u201b"} {
		s = strings.ReplaceAll(s, q, q+q)
	}
	return "'" + s + "'"
}

// cutWindows splits a Windows path at its last separator, on any platform.
func cutWindows(p string) (dir, base string) {
	i := strings.LastIndexAny(p, `\/`)
	if i < 0 {
		return "", p
	}
	return p[:i], p[i+1:]
}

func installForWindows(version, exe string) Install {
	if strings.Contains(strings.ToLower(exe), wingetPackages) {
		return Install{Method: "winget", RestartNote: restartNote, Commands: []Command{
			{"Stop the service", "admiral service stop"},
			{"Upgrade with WinGet", "winget upgrade jbuffin.Admiral"},
			{"Start the service", "admiral service start"},
		}}
	}
	bin, _ := cutWindows(exe)
	root, dir := cutWindows(bin)
	inBin := strings.EqualFold(dir, "bin")
	checkout := false
	if inBin {
		_, err := os.Stat(root + `\.git`)
		checkout = err == nil
	}
	switch {
	case version == "dev" || isDescribe(version) || checkout:
		return Install{Method: "source", RestartNote: windowsRebuilt, Commands: []Command{
			{"Pull the latest source", "git -C " + quoteWindows(root) + " pull"},
			// Without GOOS, make release builds no Windows binary.
			{"Build Admiral", "make -C " + quoteWindows(root) + " release GOOS=windows"},
		}}
	case !inBin:
		return Install{Method: "script", RestartNote: windowsElsewhere, Commands: []Command{
			{`Upgrade with the install script in PowerShell (it installs to %LOCALAPPDATA%\Programs\Admiral; this Admiral is not in a bin directory)`, runInstallPS1},
		}}
	}
	return Install{Method: "script", RestartNote: restartNote, Commands: []Command{
		{"Upgrade with the install script in PowerShell", "$env:PREFIX=" + quoteWindows(root) + "; " + runInstallPS1},
	}}
}
