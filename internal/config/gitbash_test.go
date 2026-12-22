// Git Bash is found the way Claude Code finds it, on a machine the test describes.
package config

import (
	"strings"
	"testing"
)

// windowsMachine answers like Windows: names and paths without case, either separator.
func windowsMachine(env map[string]string, files ...string) (func(string) string, func(string) bool) {
	fold := func(p string) string { return strings.ToLower(strings.ReplaceAll(p, "/", `\`)) }
	have := map[string]bool{}
	for _, f := range files {
		have[fold(f)] = true
	}
	return func(name string) string {
			for k, v := range env {
				if strings.EqualFold(k, name) {
					return v
				}
			}
			return ""
		}, func(p string) bool {
			return have[fold(p)]
		}
}

func TestFindGitBashOnWindows(t *testing.T) {
	t.Parallel()
	const (
		system  = `C:\Program Files\Git\bin\bash.exe`
		x86     = `C:\Program Files (x86)\Git\bin\bash.exe`
		user    = `C:\Users\me\AppData\Local\Programs\Git\bin\bash.exe`
		custom  = `D:\tools\Git\bin\bash.exe`
		gitExe  = `D:\tools\Git\cmd\git.exe`
		wsl     = `C:\Windows\System32\bash.exe`
		named   = `E:\portable\bin\bash.exe`
		gitBash = `E:\portable\git-bash.exe`
	)
	base := map[string]string{
		"ProgramFiles":      `C:\Program Files`,
		"ProgramFiles(x86)": `C:\Program Files (x86)`,
		"LOCALAPPDATA":      `C:\Users\me\AppData\Local`,
		"Path":              `C:\Windows\System32;D:\tools\Git\cmd`,
	}
	for _, c := range []struct {
		name  string
		set   string // CLAUDE_CODE_GIT_BASH_PATH
		path  string // replaces the machine's PATH
		files []string
		want  string
	}{
		{name: "the variable wins over an install", set: named, files: []string{named, system}, want: named},
		{name: "a variable naming no file is ignored", set: named, files: []string{system}, want: system},
		{name: "a variable naming another program is ignored", set: gitBash, files: []string{gitBash, system}, want: system},
		{name: "the machine install", files: []string{system}, want: system},
		{name: "the 32-bit install", files: []string{x86}, want: x86},
		{name: "the per-user install", files: []string{user}, want: user},
		{name: "an install found by its git.exe on PATH", files: []string{gitExe, custom}, want: custom},
		{name: "a PATH entry at Git's bin", path: `D:\tools\Git\bin`, files: []string{`D:\tools\Git\bin\git.exe`, gitExe, custom}, want: custom},
		{name: "a portable Git", path: `E:\PortableGit\bin\`, files: []string{`E:\PortableGit\bin\git.exe`, `E:\PortableGit\git-bash.exe`, `E:\PortableGit\bin\bash.exe`}, want: `E:\PortableGit\bin\bash.exe`},
		// Any local user can make C:\bin, so a git.exe one folder down does not name it.
		{name: "a drive root is never taken for Git", path: `C:\tools`, files: []string{`C:\tools\git.exe`, `C:\cmd\git.exe`, `C:\git-bash.exe`, `C:\bin\bash.exe`}},
		{name: "a folder that is not a Git install", path: `D:\stuff\tools`, files: []string{`D:\stuff\tools\git.exe`, `D:\stuff\bin\bash.exe`}},
		{name: "no Git for Windows"},
		{name: "WSL's bash on PATH is not Git Bash", files: []string{wsl}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			env := map[string]string{"CLAUDE_CODE_GIT_BASH_PATH": c.set}
			for k, v := range base {
				env[k] = v
			}
			if c.path != "" {
				env["Path"] = c.path
			}
			getenv, isFile := windowsMachine(env, c.files...)
			got, ok := FindGitBash("windows", getenv, isFile)
			if ok != (c.want != "") || !strings.EqualFold(strings.ReplaceAll(got, "/", `\`), c.want) {
				t.Errorf("FindGitBash = %q, %v; want %q", got, ok, c.want)
			}
		})
	}
}

func TestFindGitBashIsForWindowsAlone(t *testing.T) {
	t.Parallel()
	for _, goos := range []string{"darwin", "linux"} {
		getenv, isFile := windowsMachine(map[string]string{"CLAUDE_CODE_GIT_BASH_PATH": `C:\g\bin\bash.exe`}, `C:\g\bin\bash.exe`)
		if got, ok := FindGitBash(goos, getenv, isFile); ok || got != "" {
			t.Errorf("%s: FindGitBash = %q, %v; want none", goos, got, ok)
		}
	}
}
