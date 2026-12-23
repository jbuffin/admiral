package childenv_test

import (
	"errors"
	"os/exec"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/childenv"
)

// anyHost makes a Windows path comparable on every system: one separator, one case.
func anyHost(p string) string { return strings.ToLower(strings.ReplaceAll(p, `\`, "/")) }

func TestAToolIsFoundOnThePathOfItsEnvironmentThenUnderProgramFiles(t *testing.T) {
	const programs = `ProgramFiles=C:\Program Files`
	const tailscale = `C:\Program Files\Tailscale\tailscale.exe`
	const gh = `C:\Program Files\GitHub CLI\gh.exe`
	for _, c := range []struct {
		name, goos, tool string
		env, files       []string
		want             string // empty for not found
	}{
		{"Windows spells it Path", "windows", "gh", []string{`Path=C:\none;C:\bin`, "PathExt=.EXE"}, []string{`C:\bin\gh.exe`}, `C:\bin\gh.exe`},
		{"no PATHEXT set", "windows", "git", []string{`PATH=C:\bin`}, []string{`C:\bin\git.exe`}, `C:\bin\git.exe`},
		{"Tailscale's folder", "windows", "tailscale", []string{`Path=C:\none`, programs}, []string{tailscale}, tailscale},
		{"GitHub CLI's folder", "windows", "gh", []string{`Path=C:\none`, programs}, []string{gh}, gh},
		{"ProgramFiles in any case", "windows", "gh", []string{`PROGRAMFILES=C:\Program Files`}, []string{gh}, gh},
		{"PATH before Program Files", "windows", "gh", []string{`Path=C:\bin`, programs}, []string{gh, `C:\bin\gh.exe`}, `C:\bin\gh.exe`},
		{"Tailscale's folder before GitHub CLI's", "windows", "tool", []string{programs},
			[]string{`C:\Program Files\GitHub CLI\tool.exe`, `C:\Program Files\Tailscale\tool.exe`}, `C:\Program Files\Tailscale\tool.exe`},
		{"a relative PATH entry", "windows", "gh", []string{`Path=bin;.`}, []string{`bin\gh.exe`, `.\gh.exe`}, ""},
		{"a batch shim, as a plugin's npx is", "windows", "npx", []string{`Path=C:\node`, "PATHEXT=.EXE;.CMD"}, []string{`C:\node\npx.cmd`}, `C:\node\npx.cmd`},
		{"a Mac", "darwin", "gh", []string{"PATH=/none:/bin"}, []string{"/bin/gh"}, "/bin/gh"},
		{"Linux", "linux", "git", []string{"PATH=/bin"}, []string{"/bin/git"}, "/bin/git"},
		{"a relative entry on Linux", "linux", "gh", []string{"PATH=bin:."}, []string{"bin/gh", "gh", "./gh"}, ""},
		{"a Mac matches names exactly", "darwin", "gh", []string{"Path=/bin"}, []string{"/bin/gh"}, ""},
		{"Linux has no Program Files", "linux", "gh", []string{programs}, []string{gh}, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Cleanup(childenv.SetGOOS(c.goos))
			files := map[string]bool{}
			for _, f := range c.files {
				files[anyHost(f)] = true
			}
			got, err := childenv.Find(c.goos, c.tool, c.env, func(p string) bool { return files[anyHost(p)] })
			switch {
			case c.want == "" && !errors.Is(err, exec.ErrNotFound):
				t.Errorf("Find = %q, %v; want exec.ErrNotFound", got, err)
			case c.want != "" && (err != nil || anyHost(got) != anyHost(c.want)):
				t.Errorf("Find = %q, %v; want %s", got, err, c.want)
			}
		})
	}
}

// With no ProgramFiles, "\Tailscale" would be a folder at the root of whatever drive the server is on.
func TestNoProgramFilesMeansNoFolderAtTheDrivesRoot(t *testing.T) {
	t.Cleanup(childenv.SetGOOS("windows"))
	for _, env := range [][]string{{`Path=C:\bin`}, {`Path=C:\bin`, "ProgramFiles="}} {
		var probed []string
		_, err := childenv.Find("windows", "gh", env, func(p string) bool {
			probed = append(probed, anyHost(p))
			return false
		})
		if !errors.Is(err, exec.ErrNotFound) {
			t.Errorf("%q: err = %v, want exec.ErrNotFound", env, err)
		}
		if len(probed) == 0 {
			t.Errorf("%q: looked nowhere, not even on PATH", env)
		}
		for _, p := range probed {
			if !strings.HasPrefix(p, "c:/bin/") {
				t.Errorf("%q: looked at %s", env, p)
			}
		}
	}
}

func TestGitAndTailscaleNeverResolveToABatchFile(t *testing.T) {
	t.Cleanup(childenv.SetGOOS("windows"))
	env := []string{`Path=C:\shims;C:\bin`, "PATHEXT=.CMD;.BAT;.EXE"}
	files := map[string]bool{}
	for _, f := range []string{`C:\shims\git.cmd`, `C:\shims\tailscale.bat`, `C:\shims\npx.cmd`, `C:\bin\git.exe`, `C:\bin\tailscale.exe`} {
		files[anyHost(f)] = true
	}
	for _, c := range []struct{ tool, want string }{
		{"git", `C:\bin\git.exe`},
		{"tailscale", `C:\bin\tailscale.exe`},
		{"npx", `C:\shims\npx.cmd`},
	} {
		got, err := childenv.Find("windows", c.tool, env, func(p string) bool { return files[anyHost(p)] })
		if err != nil || anyHost(got) != anyHost(c.want) {
			t.Errorf("Find(%s) = %q, %v; want %s", c.tool, got, err, c.want)
		}
	}
}
