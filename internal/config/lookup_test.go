package config

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// slashed makes a Windows path comparable on any host: one separator, one case.
func slashed(p string) string { return strings.ToLower(strings.ReplaceAll(p, `\`, "/")) }

// disk is a file check over made-up paths: a nil value is a usable file, a missing key is no file.
func disk(files map[string]error) func(string) error {
	m := map[string]error{}
	for p, err := range files {
		m[slashed(p)] = err
	}
	return func(p string) error {
		err, ok := m[slashed(p)]
		if !ok {
			return fs.ErrNotExist
		}
		return err
	}
}

const winPathExt = ".COM;.EXE;.BAT;.CMD"

func TestWindowsLookupFindsAHarnessThroughPATHEXT(t *testing.T) {
	npm := []string{`C:\npm\claude`, `C:\npm\claude.cmd`, `C:\npm\claude.ps1`}
	for _, c := range []struct {
		name, exe, path, pathext string
		files                    []string
		want                     string
	}{
		{"bare name", "claude", `C:\none;C:\bin`, winPathExt, []string{`C:\bin\claude.exe`}, `C:\bin\claude.exe`},
		{"no PATHEXT set", "claude", `C:\bin`, "", []string{`C:\bin\claude.exe`}, `C:\bin\claude.exe`},
		{"bare name with its extension", "claude.exe", `C:\bin`, winPathExt, []string{`C:\bin\claude.exe`}, `C:\bin\claude.exe`},
		{"absolute without extension", `C:\bin\claude`, "", winPathExt, []string{`C:\bin\claude.exe`}, `C:\bin\claude.exe`},
		{"absolute with extension", `C:\bin\claude.exe`, "", winPathExt, []string{`C:\bin\claude.exe`}, `C:\bin\claude.exe`},
		{"npm shims beside an exe", "claude", `C:\npm`, winPathExt + ";.PS1", append(slices.Clone(npm), `C:\npm\claude.exe`), `C:\npm\claude.exe`},
		{"an exe later on PATH beats a shim", "claude", `C:\npm;C:\bin`, winPathExt, append(slices.Clone(npm), `C:\bin\claude.exe`), `C:\bin\claude.exe`},
	} {
		files := map[string]error{}
		for _, f := range c.files {
			files[f] = nil
		}
		got, err := lookHarness("windows", c.exe, c.path, c.pathext, disk(files))
		if err != nil || slashed(got) != slashed(c.want) {
			t.Errorf("%s: got %q, %v; want %s", c.name, got, err, c.want)
		}
	}
}

// Compared exactly: a configured path keeps its separators, one built from PATH gets Windows'.
func TestWindowsLookupKeepsTheConfiguredSpelling(t *testing.T) {
	files := map[string]error{`C:\bin\claude.exe`: nil}
	for _, c := range []struct{ exe, path, want string }{
		{"C:/bin/claude.exe", "", "C:/bin/claude.exe"},
		{"C:/bin/claude", "", "C:/bin/claude.exe"},
		{"claude", "C:/bin", `C:\bin\claude.exe`},
	} {
		got, err := lookHarness("windows", c.exe, c.path, winPathExt, disk(files))
		if err != nil || got != c.want {
			t.Errorf("%s on %q: got %q, %v; want %s", c.exe, c.path, got, err, c.want)
		}
	}
}

func TestWindowsLookupTakesAnUnusualPATHEXT(t *testing.T) {
	files := map[string]error{`C:\bin\claude.exe`: nil}
	for _, c := range []struct{ name, exe, pathext string }{
		{"an absolute .exe PATHEXT leaves out", `C:\bin\claude.exe`, ".COM"},
		{"a named .exe PATHEXT leaves out", "claude.exe", ".COM"},
		{"an entry without its dot", "claude", "EXE"},
	} {
		got, err := lookHarness("windows", c.exe, `C:\bin`, c.pathext, disk(files))
		if err != nil || got != `C:\bin\claude.exe` {
			t.Errorf("%s: got %q, %v", c.name, got, err)
		}
	}
}

// An app-execution alias, which Windows starts, stats as irregular.
func TestOnlyWindowsRunsAnIrregularFile(t *testing.T) {
	for _, c := range []struct {
		goos string
		mode fs.FileMode
		want bool
	}{
		{"windows", fs.ModeIrregular, true},
		{"windows", 0, true},
		{"windows", fs.ModeDir, false},
		{"darwin", fs.ModeIrregular, false},
		{"darwin", 0, true},
	} {
		if got := programMode(c.goos, c.mode); got != c.want {
			t.Errorf("%s %v: got %v, want %v", c.goos, c.mode, got, c.want)
		}
	}
}

// Go quotes a batch file's arguments for CommandLineToArgvW, which cmd.exe does not follow.
func TestWindowsLookupRefusesABatchShim(t *testing.T) {
	for _, shim := range []string{`C:\npm\claude.cmd`, `C:\npm\claude.bat`} {
		for _, exe := range []string{"claude", shim} {
			got, err := lookHarness("windows", exe, `C:\npm`, winPathExt, disk(map[string]error{shim: nil, `C:\npm\claude`: nil}))
			if slashed(got) != slashed(shim) || err == nil || !strings.Contains(slashed(err.Error()), slashed(filepath.Base(slashed(shim)))) {
				t.Errorf("%s as %s: got %q, %v; want the shim, refused with a reason naming it", shim, exe, got, err)
			}
		}
	}
}

func TestWindowsLookupNeverPicksAScriptOrAnyOtherFile(t *testing.T) {
	files := map[string]error{`C:\npm\claude`: nil, `C:\npm\claude.ps1`: nil, `C:\npm\claude.json`: nil}
	for _, exe := range []string{"claude", `C:\npm\claude`, `C:\npm\claude.ps1`, `C:\npm\claude.json`} {
		got, err := lookHarness("windows", exe, `C:\npm`, winPathExt+";.PS1", disk(files))
		if err == nil || !strings.Contains(err.Error(), "native .exe") || strings.HasSuffix(slashed(got), "/npm/claude.ps1") {
			t.Errorf("%s: got %q, %v; want no script, and to be told to install the native .exe", exe, got, err)
		}
	}
}

func TestLookupKeepsWhyAFileCannotBeUsed(t *testing.T) {
	for _, c := range []struct{ goos, path, file string }{
		{"windows", `C:\locked;C:\none`, `C:\locked\claude.exe`},
		{"darwin", "/locked:/none", "/locked/claude"},
	} {
		_, err := lookHarness(c.goos, "claude", c.path, winPathExt, disk(map[string]error{c.file: fs.ErrPermission}))
		if !errors.Is(err, fs.ErrPermission) || !strings.Contains(slashed(err.Error()), "locked/claude") {
			t.Errorf("%s: err = %v; want the permission error, naming the file", c.goos, err)
		}
		_, err = lookHarness(c.goos, "claude", c.path, winPathExt, disk(nil))
		if !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%s: err = %v; want not exist when nothing is there", c.goos, err)
		}
	}
}

func TestWindowsFleetEnvNamesMatchWithoutCase(t *testing.T) {
	base := []string{`Path=C:\Windows`, "Other=1"}
	for _, c := range []struct {
		name string
		own  map[string]string
		want []string
	}{
		{"inherited", nil, []string{"Other=1", `PATH=C:\Windows`}},
		{"Path from the fleet", map[string]string{"Path": `C:\fleet`}, []string{"Other=1", `PATH=C:\fleet`}},
		{"PATH from the fleet", map[string]string{"PATH": `C:\fleet`, "OTHER": "2"}, []string{"OTHER=2", `PATH=C:\fleet`}},
	} {
		got := mergeEnv("windows", base, c.own)
		slices.Sort(got)
		if !slices.Equal(got, c.want) {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
	// A fleet's PathExt is the one the lookup reads, in any casing.
	if got := mergeEnv("windows", []string{"PATHEXT=.COM"}, map[string]string{"PathExt": ".EXE"}); !slices.Equal(got, []string{"PATHEXT=.EXE"}) {
		t.Errorf("PathExt: got %q", got)
	}
	for _, c := range []struct{ goos, key, want string }{
		{"windows", "PathExt", "PATHEXT"},
		{"windows", "Path", "PATH"},
		{"windows", "Home", "Home"},
		{"linux", "PathExt", "PathExt"},
	} {
		if got := envName(c.goos, c.key); got != c.want {
			t.Errorf("envName(%s, %s) = %s, want %s", c.goos, c.key, got, c.want)
		}
	}
	got := mergeEnv("linux", []string{"Path=a", "PATH=b"}, nil)
	slices.Sort(got)
	if want := []string{"PATH=b", "Path=a"}; !slices.Equal(got, want) {
		t.Errorf("linux: got %q, want %q", got, want)
	}
}

func TestAHarnessSaysWhyItsExecutableIsNotUsable(t *testing.T) {
	plain := filepath.Join(t.TempDir(), "claude-tool")
	if err := os.WriteFile(plain, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	harness := func(exe string) Harness {
		t.Helper()
		data, err := json.Marshal(map[string]any{"version": 1, "fleets": map[string]any{"a": map[string]any{
			"name": "A", "claude": map[string]any{"executable": exe}}}})
		if err != nil {
			t.Fatal(err)
		}
		cfg, err := Parse(data)
		if err != nil {
			t.Fatal(err)
		}
		return cfg.Fleets[0].Harnesses[0]
	}
	if err := harness(self).ResolveError(); err != nil {
		t.Errorf("a usable executable: ResolveError = %v, want nil", err)
	}
	h := harness(plain)
	if _, found := h.Resolve(); found {
		t.Fatal("a file that cannot run was found")
	}
	if err := h.ResolveError(); err == nil || !strings.Contains(err.Error(), "claude-tool") {
		t.Errorf("ResolveError = %v; want a reason naming the file", err)
	}
}
