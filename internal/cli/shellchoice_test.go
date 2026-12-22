// Which shell or editor the status line and config edit run on Windows.
package cli

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/config"
)

const (
	fakeDirEnv    = "ADMIRAL_TEST_FAKE_DIR"
	fakeStdoutEnv = "ADMIRAL_TEST_FAKE_STDOUT"
	fakeEditEnv   = "ADMIRAL_TEST_FAKE_EDIT"

	// Unix takes this whole Windows path as one file name, so PATH finds a fake by it.
	installedBash = `C:\Program Files\Git\bin\bash.exe`
)

type fakeRun struct {
	Args   []string
	Stdin  string
	Marked string
}

// The test binary under a fake's name records how it was run, and as an editor rewrites the file it is given last.
func init() {
	dir, name := os.Getenv(fakeDirEnv), os.Args[0]
	if dir == "" || strings.HasSuffix(name, ".test") || strings.HasSuffix(name, ".test.exe") {
		return
	}
	name = name[strings.LastIndexAny(name, `\/`)+1:]
	run := fakeRun{Args: os.Args[1:], Marked: os.Getenv(statuslineMarker)}
	if name == "bash.exe" && os.Getenv(fakeStdoutEnv) != "" {
		in, _ := io.ReadAll(os.Stdin)
		run.Stdin = string(in)
		_, _ = os.Stdout.WriteString(os.Getenv(fakeStdoutEnv))
	}
	if edit := os.Getenv(fakeEditEnv); edit != "" && len(run.Args) > 0 {
		if err := os.WriteFile(run.Args[len(run.Args)-1], []byte(edit), 0o600); err != nil {
			os.Exit(1)
		}
	}
	b, _ := json.Marshal(run)
	if os.WriteFile(filepath.Join(dir, name+".ran"), b, 0o600) != nil {
		os.Exit(1)
	}
	os.Exit(0)
}

// fakePrograms makes PATH hold only the named fakes and returns a reader of how each was run.
func fakePrograms(t *testing.T, names ...string) func(name string) (fakeRun, bool) {
	t.Helper()
	bin, ran := t.TempDir(), t.TempDir()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range names {
		path := filepath.Join(bin, name)
		// Windows needs a privilege for a symlink; a copy written here is never busy there.
		if runtime.GOOS == "windows" {
			b, err := os.ReadFile(self)
			if err != nil {
				t.Fatal(err)
			}
			err = os.WriteFile(path, b, 0o700)
			if err != nil {
				t.Fatal(err)
			}
		} else if err := os.Symlink(self, path); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin)
	t.Setenv(fakeDirEnv, ran)
	return func(name string) (fakeRun, bool) {
		t.Helper()
		name = name[strings.LastIndexAny(name, `\/`)+1:]
		b, err := os.ReadFile(filepath.Join(ran, name+".ran"))
		if err != nil {
			return fakeRun{}, false
		}
		var r fakeRun
		if err := json.Unmarshal(b, &r); err != nil {
			t.Fatal(err)
		}
		return r, true
	}
}

func needFileNamedAsAWindowsPath(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("needs a file system that takes a Windows path as one file name")
	}
}

func runStatuslineSplit(r *slRig, stdin string, args ...string) (stdout, stderr string) {
	r.t.Helper()
	var o, e bytes.Buffer
	if err := runStatusline(args, IO{In: strings.NewReader(stdin), Out: &o, Err: &e}, r.env); err != nil {
		r.t.Fatalf("runStatusline = %v, want nil always", err)
	}
	return o.String(), e.String()
}

func TestStatuslineOnWindowsRunsTheLineWholeInGitBash(t *testing.T) {
	needFileNamedAsAWindowsPath(t)
	const line = `"C:\Tools\my line.exe" --fmt '%s  %s' "$HOME" | cat; echo done\n`
	for _, c := range []struct{ name, variable, bash string }{
		{"the installed Git Bash", "", installedBash},
		{"the one CLAUDE_CODE_GIT_BASH_PATH names", `D:\own\bin\bash.exe`, `D:\own\bin\bash.exe`},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newSLRig(t)
			windowsStation(t, "windows", c.bash)
			t.Setenv(config.GitBashEnv, c.variable)
			ran := fakePrograms(t, c.bash)
			t.Setenv(fakeStdoutEnv, "from git bash")
			r.userStatusLine(line)
			out, errOut := runStatuslineSplit(r, sample(t))
			if out != "from git bash" {
				t.Errorf("stdout = %q (stderr %q), want Git Bash's output", out, errOut)
			}
			got, ok := ran(c.bash)
			if !ok {
				t.Fatalf("%s was not run", c.bash)
			}
			if !slices.Equal(got.Args, []string{"-c", line}) {
				t.Errorf("Git Bash got %q, want -c and the engineer's line untouched", got.Args)
			}
			if got.Stdin != sample(t) || got.Marked == "" {
				t.Errorf("Git Bash read %q with %s=%q, want the status JSON and the marker", got.Stdin, statuslineMarker, got.Marked)
			}
		})
	}
}

func TestStatuslineOnWindowsWithoutGitBashKeepsItsPartAndSaysWhy(t *testing.T) {
	const want = "Git for Windows is needed to run your status line"
	for _, c := range []struct {
		name, line string
		args       []string
		warns      bool
	}{
		{name: "no line of the engineer's"},
		{name: "a line that is Admiral's own", line: "admiral statusline"},
		{name: "the chat, which shows none", line: "echo mine", args: []string{"--chat"}},
		{name: "a line to run", line: "echo mine", warns: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newSLRig(t)
			windowsStation(t, "windows", "")
			ran := fakePrograms(t, "sh", "bash", "bash.exe")
			if c.line != "" {
				r.userStatusLine(c.line)
			}
			out, errOut := runStatuslineSplit(r, sample(t), c.args...)
			if out != "" {
				t.Errorf("stdout = %q, want nothing", out)
			}
			for _, shell := range []string{"sh", "bash", "bash.exe"} {
				if got, ok := ran(shell); ok {
					t.Errorf("%s ran with %q: without Git Bash no shell may stand in", shell, got.Args)
				}
			}
			r.keptValue()
			if !c.warns {
				if errOut != "" {
					t.Errorf("stderr = %q, want nothing", errOut)
				}
				return
			}
			if !strings.Contains(errOut, want) || strings.Count(strings.TrimSuffix(errOut, "\n"), "\n") != 0 {
				t.Errorf("stderr = %q, want one line saying %q", errOut, want)
			}
		})
	}
}

const (
	configBefore = `{"version":1,"fleets":{}}`
	configAfter  = `{"version":1,"fleets":{"side":{"name":"Side","codex":{"executable":"/nonexistent/codex"}}}}`
)

// editRig is a Windows station with a config.json and a temporary directory of its own.
func editRig(t *testing.T, gitBash string) (configPath, tmp string) {
	t.Helper()
	dir := windowsStation(t, "windows", gitBash)
	configPath = filepath.Join(dir, config.FileName)
	writeFile(t, configPath, configBefore)
	tmp = t.TempDir()
	for _, name := range []string{"TMPDIR", "TMP", "TEMP"} {
		t.Setenv(name, tmp)
	}
	return configPath, tmp
}

func edit(t *testing.T) (output string, err error) {
	t.Helper()
	var out bytes.Buffer
	err = Config([]string{"edit"}, IO{In: strings.NewReader(""), Out: &out, Err: &out})
	return out.String(), err
}

func wantConfig(t *testing.T, path, want string) {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil || string(got) != want {
		t.Errorf("config.json = %s (%v), want %s", got, err, want)
	}
}

func TestConfigEditOnWindowsWithoutAnEditorOpensNotepad(t *testing.T) {
	for _, c := range []struct{ name, gitBash string }{
		{"without Git Bash", ""},
		{"with Git Bash", installedBash},
	} {
		t.Run(c.name, func(t *testing.T) {
			path, _ := editRig(t, c.gitBash)
			t.Setenv("EDITOR", "")
			ran := fakePrograms(t, "notepad.exe", "vi")
			t.Setenv(fakeEditEnv, configAfter)
			if out, err := edit(t); err != nil {
				t.Fatalf("config edit: %v\n%s", err, out)
			}
			got, ok := ran("notepad.exe")
			if !ok || len(got.Args) != 1 || filepath.Base(got.Args[0]) != config.FileName {
				t.Errorf("notepad.exe ran = %v with %q, want the file to edit as its one argument", ok, got.Args)
			}
			if _, ok := ran("vi"); ok {
				t.Error("vi ran on Windows")
			}
			wantConfig(t, path, configAfter)
		})
	}
}

func TestConfigEditOnWindowsRunsTheEditorWholeInGitBash(t *testing.T) {
	needFileNamedAsAWindowsPath(t)
	const editor = `"C:\Program Files\My Editor\e.exe" -w  --title 'a  b'`
	path, _ := editRig(t, installedBash)
	t.Setenv("EDITOR", editor)
	ran := fakePrograms(t, installedBash)
	t.Setenv(fakeEditEnv, configAfter)
	if out, err := edit(t); err != nil {
		t.Fatalf("config edit: %v\n%s", err, out)
	}
	got, ok := ran(installedBash)
	if !ok || len(got.Args) < 3 || got.Args[0] != "-c" {
		t.Fatalf("Git Bash ran = %v with %q, want -c, a command and the file", ok, got.Args)
	}
	command, file := got.Args[1], got.Args[len(got.Args)-1]
	if !strings.HasPrefix(command, editor+" ") {
		t.Errorf("command = %q, want the engineer's $EDITOR untouched at its start", command)
	}
	if filepath.Base(file) != config.FileName || strings.Contains(command, config.FileName) {
		t.Errorf("Git Bash got %q, want the file as an argument and never in the command", got.Args)
	}
	wantConfig(t, path, configAfter)
}

func TestConfigEditOnWindowsWithoutGitBashRefusesAnEditorVariable(t *testing.T) {
	path, tmp := editRig(t, "")
	t.Setenv("EDITOR", "code --wait")
	ran := fakePrograms(t, "sh", "bash", "bash.exe", "notepad.exe")
	t.Setenv(fakeEditEnv, configAfter)
	out, err := edit(t)
	const want = "Git for Windows is needed to run $EDITOR"
	if err == nil || err.Error() != want {
		t.Errorf("config edit = %v, output %q; want the error %q", err, out, want)
	}
	for _, name := range []string{"sh", "bash", "bash.exe", "notepad.exe"} {
		if got, ok := ran(name); ok {
			t.Errorf("%s ran with %q, want nothing run", name, got.Args)
		}
	}
	wantConfig(t, path, configBefore)
	if left, err := os.ReadDir(tmp); err != nil || len(left) != 0 {
		t.Errorf("left %v (%v) in the temporary directory", left, err)
	}
}
