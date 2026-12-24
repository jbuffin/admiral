package editors

import (
	"os/exec"
	"strings"
	"testing"
)

func TestVSCodeIsFoundOnWindowsByItsCodeCommandOrItsInstallFolders(t *testing.T) {
	installed := map[string]string{
		"LOCALAPPDATA":      `C:\Users\me\AppData\Local`,
		"ProgramFiles":      `C:\Program Files`,
		"ProgramFiles(x86)": `C:\Program Files (x86)`,
	}
	slashes := func(p string) string { return strings.ReplaceAll(p, `\`, "/") }
	for _, c := range []struct {
		name   string
		env    map[string]string
		onPath bool
		there  string
		want   bool
	}{
		{name: "nothing installed", env: installed},
		{name: "code on PATH", env: installed, onPath: true, want: true},
		{name: "the user install", env: installed, there: "C:/Users/me/AppData/Local/Programs/Microsoft VS Code", want: true},
		{name: "the system install", env: installed, there: "C:/Program Files/Microsoft VS Code", want: true},
		{name: "the 32-bit system install", env: installed, there: "C:/Program Files (x86)/Microsoft VS Code", want: true},
		// Every relative folder "exists": unset variables must not send the lookup into the working directory.
		{name: "no environment", there: "relative"},
	} {
		d := detector{
			lookPath: func(name string) (string, error) {
				if c.onPath && name == "code" {
					return `C:\tools\code.cmd`, nil
				}
				return "", exec.ErrNotFound
			},
			isDir: func(p string) bool {
				if c.there == "relative" {
					return !strings.HasPrefix(p, "C:")
				}
				return slashes(p) == c.there
			},
			getenv: func(name string) string { return c.env[name] },
		}
		if got := installedOnWindows(d); got != c.want {
			t.Errorf("%s: installed = %v, want %v", c.name, got, c.want)
		}
	}
}
