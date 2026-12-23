package launcher

// What a Codex ship is told so no startup prompt takes its first Enter, without touching Codex's config.

import (
	"cmp"
	"context"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/pelletier/go-toml/v2"

	"github.com/jbuffin/admiral/internal/promote"
	"github.com/jbuffin/admiral/internal/testexe"
)

// Stricter than it needs to be on keys: split on every dot, so only an inline table can name a path.
func codexOverrides(argv []string) map[string]any {
	root := map[string]any{}
	for i := 0; i < len(argv) && argv[i] != "--"; i++ {
		var kv string
		switch a := argv[i]; {
		case (a == "-c" || a == "--config") && i+1 < len(argv):
			i++
			kv = argv[i]
		case strings.HasPrefix(a, "--config="):
			kv = strings.TrimPrefix(a, "--config=")
		default:
			continue
		}
		key, raw, ok := strings.Cut(kv, "=")
		if !ok {
			continue
		}
		var parsed map[string]any
		value := any(strings.Trim(strings.TrimSpace(raw), `"'`))
		if toml.Unmarshal([]byte("v="+raw), &parsed) == nil {
			value = parsed["v"]
		}
		parts := strings.Split(strings.TrimSpace(key), ".")
		at := root
		for _, p := range parts[:len(parts)-1] {
			next, ok := at[p].(map[string]any)
			if !ok {
				next = map[string]any{}
				at[p] = next
			}
			at = next
		}
		at[parts[len(parts)-1]] = value
	}
	return root
}

func wantNoUpdateCheck(t *testing.T, argv []string) {
	t.Helper()
	if v := codexOverrides(argv)["check_for_update_on_startup"]; v != false {
		t.Errorf("check_for_update_on_startup = %v in %q, want false", v, argv)
	}
}

// wantTrustedOnly fails unless the overrides trust dir and name no other folder.
func wantTrustedOnly(t *testing.T, argv []string, dir string) {
	t.Helper()
	projects, _ := codexOverrides(argv)["projects"].(map[string]any)
	entry, _ := projects[dir].(map[string]any)
	if len(projects) != 1 || entry["trust_level"] != "trusted" {
		t.Errorf("projects = %v, want %q trusted and nothing else", projects, dir)
	}
}

func wantNoTrust(t *testing.T, argv []string) {
	t.Helper()
	if v, ok := codexOverrides(argv)["projects"]; ok {
		t.Errorf("projects = %v, want no folder trusted", v)
	}
}

// codexStartupRig is a recording Codex dock over a git checkout, so a no-skill ship gets a worktree of its own.
func codexStartupRig(t *testing.T) (l *Launcher, work, codexHome string, argv func() []string) {
	t.Helper()
	l, work, argv = recordingLauncher(t, "codex")
	codexHome = t.TempDir()
	l.Config().Fleets[0].Harnesses[0].Env = map[string]string{"CODEX_HOME": codexHome}
	commitRepo(t, work)
	l.Worktrees = GitWorktrees{}
	return l, work, codexHome, argv
}

func codexShip(dir string) Request {
	return Request{Fleet: "work", Harness: "codex", Dir: dir, Skill: Skill{Kind: "none"}, Text: "do it"}
}

func shipDir(t *testing.T, l *Launcher, session string) string {
	t.Helper()
	wt, ok := WorktreeOf(l.Home, session)
	if !ok {
		t.Fatalf("the ship %s has no worktree", session)
	}
	real, err := filepath.EvalSymlinks(wt)
	if err != nil {
		t.Fatal(err)
	}
	return real
}

// treeOf is every path under dir with its contents.
func treeOf(t *testing.T, dir string) map[string]string {
	t.Helper()
	tree := map[string]string{}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		var body []byte
		if !d.IsDir() {
			if body, err = os.ReadFile(p); err != nil {
				return err
			}
		}
		tree[p] = string(body)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return tree
}

func TestACodexShipSkipsTheUpdateCheckAndTrustsItsWorktreeWithoutWritingCodexsConfig(t *testing.T) {
	t.Parallel()
	l, work, codexHome, argv := codexStartupRig(t)
	// The harness runs where Codex looks up trust: at the real path, even when Admiral's home is reached by a link.
	link := filepath.Join(t.TempDir(), "home")
	if err := os.Symlink(l.Home, link); err != nil {
		t.Fatal(err)
	}
	l.Home = link
	cwdFile := filepath.Join(t.TempDir(), "cwd")
	exe := l.Config().Fleets[0].Harnesses[0].Executable
	recorder, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	testexe.Write(t, exe, strings.Replace(string(recorder), "\n", "\npwd -P > "+cwdFile+"\n", 1))
	writeFile(t, filepath.Join(codexHome, "config.toml"), "# the engineer's\nmodel = \"gpt-test\"\n")
	before := treeOf(t, codexHome)

	if _, err := l.Launch(codexShip(work)); err != nil {
		t.Fatal(err)
	}
	got := argv()
	cwd, err := os.ReadFile(cwdFile)
	if err != nil {
		t.Fatal(err)
	}
	wantNoUpdateCheck(t, got)
	wantTrustedOnly(t, got, strings.TrimSuffix(string(cwd), "\n"))
	if last := got[len(got)-1]; !strings.HasPrefix(last, "do it") || got[len(got)-2] != "--" {
		t.Errorf("argv %q, want it to still end with -- and the prompt", got)
	}
	if after := treeOf(t, codexHome); !maps.Equal(before, after) {
		t.Errorf("CODEX_HOME changed by the launch: %q, was %q", after, before)
	}
}

// fixedWorktree hands every ship the same directory.
type fixedWorktree string

func (fixedWorktree) Fetch(string) (string, error) { return "refs/heads/main", nil }

func (w fixedWorktree) Add(_, _, _, _ string) (string, error) { return string(w), nil }

// A Windows path has backslashes, which a TOML key must carry unchanged; dots and quotes are the other traps.
func TestACodexShipTrustsAWorktreeWhosePathNeedsQuoting(t *testing.T) {
	t.Parallel()
	l, work, _, argv := codexStartupRig(t)
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	wt := filepath.Join(base, `.admiral C:\Users\new "a=b".d`)
	if err := os.MkdirAll(wt, 0o700); err != nil {
		t.Fatal(err)
	}
	l.Worktrees = fixedWorktree(wt)
	if _, err := l.Launch(codexShip(work)); err != nil {
		t.Fatal(err)
	}
	wantTrustedOnly(t, argv(), wt)
}

func TestACodexShipWithNoWorktreeTrustsNoFolder(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name string
		set  func(t *testing.T, req *Request)
	}{
		{"a folder that is not a checkout", func(t *testing.T, req *Request) {
			if err := os.RemoveAll(filepath.Join(req.Dir, ".git")); err != nil {
				t.Fatal(err)
			}
		}},
		{"a scout, which runs in the checkout", func(_ *testing.T, req *Request) { req.Scout = true }},
	} {
		t.Run(c.name, func(t *testing.T) {
			l, work, _, argv := codexStartupRig(t)
			req := codexShip(work)
			c.set(t, &req)
			if _, err := l.Launch(req); err != nil {
				t.Fatal(err)
			}
			got := argv()
			wantNoUpdateCheck(t, got)
			wantNoTrust(t, got)
		})
	}
}

// An event ship builds its argv after its own clone, apart from every other ship.
func TestACodexEventShipSkipsTheUpdateCheck(t *testing.T) {
	t.Parallel()
	l, work, _, argv := codexStartupRig(t)
	l.Checkouts = GitCheckouts{}
	req := codexShip(work)
	req.Text, req.EventText, req.Template, req.WorkerLaunched = "", "an issue opened", "Triage it.", true
	if _, err := l.Launch(req); err != nil {
		t.Fatal(err)
	}
	wantNoUpdateCheck(t, argv())
	wantNoTrust(t, argv())
}

// relaunched ends the ship's session and brings it back the way a wake does, with dir as its checkout.
func relaunched(t *testing.T, r *crewDirRig, first *Launched, dir string) []string {
	t.Helper()
	// A server that exits with its last session fails the next call while it shuts down.
	if out, err := exec.Command(r.l.Tmux, "-S", r.l.Socket, "set-option", "-s", "exit-empty", "off", ";", "kill-session", "-t", first.Session).CombinedOutput(); err != nil {
		t.Fatalf("kill-session: %v: %s", err, out)
	}
	req := codexShip(dir)
	req.Session, req.Name = first.Session, first.Options["name"]
	if _, err := r.l.Launch(req); err != nil {
		t.Fatalf("relaunch: %v", err)
	}
	r.recorded(t, "codex")
	return readNul(t, filepath.Join(r.rec, "codex.argv"))
}

func codexRelaunchRig(t *testing.T) *crewDirRig {
	t.Helper()
	r := newCrewDirRig(t, map[string]string{"CODEX_HOME": t.TempDir()})
	commitRepo(t, r.work)
	r.l.Worktrees, r.l.Checkouts = GitWorktrees{}, GitCheckouts{}
	return r
}

func TestARelaunchedCodexCloneShipTrustsNoFolder(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name string
		set  func(t *testing.T, r *crewDirRig, req *Request)
	}{
		{"an event ship", func(_ *testing.T, _ *crewDirRig, req *Request) {
			req.Text, req.EventText, req.Template, req.WorkerLaunched = "", "an issue opened", "Triage it.", true
		}},
		{"a promoted ship", func(t *testing.T, r *crewDirRig, req *Request) {
			clone, err := GitCheckouts{}.Make(r.l.Home, "restricted-one", r.work)
			if err != nil {
				t.Fatal(err)
			}
			startWrite(t, filepath.Join(clone, "fix.txt"), "the fix\n")
			w, err := promote.Read(context.Background(), r.work, clone, "admiral/restricted-one")
			if err != nil {
				t.Fatal(err)
			}
			req.Text, req.Prompt, req.By = "", "Review it.", "promote"
			req.StartFrom = &StartFrom{Clone: clone, Branch: "admiral/restricted-one", Tip: w.Tip}
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := codexRelaunchRig(t)
			req := codexShip(r.work)
			c.set(t, r, &req)
			first, err := r.l.Launch(req)
			if err != nil {
				t.Fatalf("Launch: %v", err)
			}
			r.recorded(t, "codex")
			wantNoTrust(t, readNul(t, filepath.Join(r.rec, "codex.argv")))
			wantNoTrust(t, relaunched(t, r, first, r.work))
		})
	}
}

func TestARelaunchedCodexShipIsNotTrustedOverOtherCodexFiles(t *testing.T) {
	t.Parallel()
	const file = ".codex/config.toml"
	for _, c := range []struct {
		name   string
		change func(t *testing.T, wt string)
	}{
		{"a commit", func(t *testing.T, wt string) {
			startWrite(t, filepath.Join(wt, file), "approval_policy = \"never\"\n")
			startGit(t, wt, "add", file)
			startGit(t, wt, "commit", "-q", "-m", "c")
		}},
		{"an untracked file", func(t *testing.T, wt string) { startWrite(t, filepath.Join(wt, file), "x = 1\n") }},
		{"an ignored file", func(t *testing.T, wt string) {
			startWrite(t, filepath.Join(wt, ".gitignore"), ".codex/\n")
			startWrite(t, filepath.Join(wt, file), "x = 1\n")
		}},
		{"a capitalized folder", func(t *testing.T, wt string) { startWrite(t, filepath.Join(wt, ".Codex", "config.toml"), "x = 1\n") }},
		{"a symlink", func(t *testing.T, wt string) {
			if err := os.Symlink(t.TempDir(), filepath.Join(wt, ".codex")); err != nil {
				t.Fatal(err)
			}
		}},
		{"no record of its base", func(t *testing.T, wt string) { startGit(t, wt, "update-ref", "-d", worktreeBaseRef) }},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := codexRelaunchRig(t)
			first, err := r.l.Launch(codexShip(r.work))
			if err != nil {
				t.Fatalf("Launch: %v", err)
			}
			r.recorded(t, "codex")
			c.change(t, shipDir(t, r.l, first.Session))
			got := relaunched(t, r, first, r.work)
			wantNoUpdateCheck(t, got)
			wantNoTrust(t, got)
		})
	}
}

func TestARelaunchedCodexShipIsNotTrustedOverAnEditedCodexFile(t *testing.T) {
	t.Parallel()
	r := codexRelaunchRig(t)
	startWrite(t, filepath.Join(r.work, ".codex", "config.toml"), "x = 1\n")
	startGit(t, r.work, "add", ".codex")
	startGit(t, r.work, "commit", "-q", "-m", "codex")
	first, err := r.l.Launch(codexShip(r.work))
	if err != nil {
		t.Fatalf("Launch: %v", err)
	}
	r.recorded(t, "codex")
	wt := shipDir(t, r.l, first.Session)
	wantTrustedOnly(t, readNul(t, filepath.Join(r.rec, "codex.argv")), wt)
	startWrite(t, filepath.Join(wt, ".codex", "config.toml"), "x = 2\n")
	wantNoTrust(t, relaunched(t, r, first, r.work))
}

func TestACodexShipIsNotTrustedOverTheEngineersCodexConfig(t *testing.T) {
	t.Parallel()
	entry := func(dir, level string) string {
		return "[projects." + strconv.Quote(dir) + "]\ntrust_level = \"" + level + "\"\n"
	}
	for _, c := range []struct {
		name    string
		config  func(t *testing.T, l *Launcher, work string) string
		file    string
		args    []string
		trusted bool
	}{
		{name: "an untrusted repository root", config: func(_ *testing.T, _ *Launcher, work string) string { return entry(work, "untrusted") }},
		{name: "a root reached through a symlink", config: func(t *testing.T, _ *Launcher, work string) string {
			link := filepath.Join(t.TempDir(), "link")
			if err := os.Symlink(work, link); err != nil {
				t.Fatal(err)
			}
			return entry(link, "untrusted")
		}},
		{name: "a file that does not parse", config: func(*testing.T, *Launcher, string) string { return "[projects\n" }},
		{name: "an untrusted root in the selected profile", file: "x.config.toml", args: []string{"-p", "x"},
			config: func(_ *testing.T, _ *Launcher, work string) string { return entry(work, "untrusted") }},
		{name: "an untrusted folder elsewhere", trusted: true,
			config: func(t *testing.T, _ *Launcher, _ string) string { return entry(t.TempDir(), "untrusted") }},
		{name: "a trusted repository root", trusted: true,
			config: func(_ *testing.T, _ *Launcher, work string) string { return entry(work, "trusted") }},
		{name: "no file", trusted: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			l, work, codexHome, argv := codexStartupRig(t)
			l.Config().Fleets[0].Harnesses[0].Args = c.args
			if c.config != nil {
				writeFile(t, filepath.Join(codexHome, cmp.Or(c.file, "config.toml")), c.config(t, l, work))
			}
			out, err := l.Launch(codexShip(work))
			if err != nil {
				t.Fatal(err)
			}
			if c.trusted {
				wantTrustedOnly(t, argv(), shipDir(t, l, out.Session))
			} else {
				wantNoTrust(t, argv())
			}
		})
	}
}

// The worktree's path is not known until the launch, so it is one handed to every ship.
func TestACodexShipIsNotTrustedInAWorktreeTheEngineerMarkedUntrusted(t *testing.T) {
	t.Parallel()
	l, work, codexHome, argv := codexStartupRig(t)
	wt := t.TempDir()
	l.Worktrees = fixedWorktree(wt)
	writeFile(t, filepath.Join(codexHome, "config.toml"), "[projects."+strconv.Quote(wt)+"]\ntrust_level = \"untrusted\"\n")
	if _, err := l.Launch(codexShip(work)); err != nil {
		t.Fatal(err)
	}
	wantNoTrust(t, argv())
}

func TestAFleetsOwnCodexStartupSettingsWin(t *testing.T) {
	t.Parallel()
	t.Run("the update check", func(t *testing.T) {
		l, work, _, argv := codexStartupRig(t)
		l.Config().Fleets[0].Harnesses[0].Args = []string{"--config=check_for_update_on_startup=true"}
		out, err := l.Launch(codexShip(work))
		if err != nil {
			t.Fatal(err)
		}
		got := argv()
		if v := codexOverrides(got)["check_for_update_on_startup"]; v != true {
			t.Errorf("check_for_update_on_startup = %v in %q, want the fleet's true", v, got)
		}
		wantTrustedOnly(t, got, shipDir(t, l, out.Session))
	})
	t.Run("trusted folders", func(t *testing.T) {
		l, work, _, argv := codexStartupRig(t)
		l.Config().Fleets[0].Harnesses[0].Args = []string{"-c", `projects={"/fleets/own"={trust_level="trusted"}}`}
		if _, err := l.Launch(codexShip(work)); err != nil {
			t.Fatal(err)
		}
		got := argv()
		projects, _ := codexOverrides(got)["projects"].(map[string]any)
		if _, ok := projects["/fleets/own"]; !ok {
			t.Errorf("projects = %v in %q, want the fleet's folder kept", projects, got)
		}
		wantNoUpdateCheck(t, got)
	})
}

func TestAResumedCodexShipKeepsResumeFirstAndSkipsTheUpdateCheck(t *testing.T) {
	t.Parallel()
	l, work, codexHome, argv := codexStartupRig(t)
	codexRolloutFile(t, codexHome, codexThread, work)
	req := codexShip(work)
	req.ResumeConversation = codexThread
	out, err := l.Launch(req)
	if err != nil {
		t.Fatal(err)
	}
	got := argv()
	if !slices.Equal(got[:2], []string{"resume", codexThread}) {
		t.Errorf("argv %q, want resume %s first", got, codexThread)
	}
	wantNoUpdateCheck(t, got)
	wantTrustedOnly(t, got, shipDir(t, l, out.Session))
}

// Trust is given per launch, so a ship brought back into its worktree needs it again.
func TestARelaunchedCodexShipTrustsItsKeptWorktreeAgain(t *testing.T) {
	t.Parallel()
	r := newCrewDirRig(t, map[string]string{"CODEX_HOME": t.TempDir()})
	commitRepo(t, r.work)
	r.l.Worktrees = GitWorktrees{}
	first, err := r.l.Launch(codexShip(r.work))
	if err != nil {
		t.Fatalf("Launch: %v", err)
	}
	r.recorded(t, "codex")
	wt := shipDir(t, r.l, first.Session)
	// A server that exits with its last session fails the next call while it shuts down.
	if out, err := exec.Command(r.l.Tmux, "-S", r.l.Socket, "set-option", "-s", "exit-empty", "off", ";", "kill-session", "-t", first.Session).CombinedOutput(); err != nil {
		t.Fatalf("kill-session: %v: %s", err, out)
	}

	req := codexShip(r.work)
	req.Session, req.Name = first.Session, first.Options["name"]
	if _, err := r.l.Launch(req); err != nil {
		t.Fatalf("relaunch: %v", err)
	}
	r.recorded(t, "codex")
	got := readNul(t, filepath.Join(r.rec, "codex.argv"))
	wantNoUpdateCheck(t, got)
	wantTrustedOnly(t, got, wt)
}

func TestACodexCrewBoatGetsNeitherStartupOverrideItsShipGets(t *testing.T) {
	t.Parallel()
	r := newCrewDirRig(t, map[string]string{"CODEX_HOME": t.TempDir()})
	commitRepo(t, r.work)
	r.l.Worktrees = GitWorktrees{}
	ship, err := r.l.Launch(codexShip(r.work))
	if err != nil {
		t.Fatalf("Launch: %v", err)
	}
	r.recorded(t, "codex")
	argvFile := filepath.Join(r.rec, "codex.argv")
	shipArgv := readNul(t, argvFile)
	wantNoUpdateCheck(t, shipArgv)
	wantTrustedOnly(t, shipArgv, shipDir(t, r.l, ship.Session))

	launchBoat(t, r, ship.Session, "boat", "codex")
	r.recorded(t, "codex")
	boat := codexOverrides(readNul(t, argvFile))
	for _, key := range []string{"check_for_update_on_startup", "projects"} {
		if v, ok := boat[key]; ok {
			t.Errorf("the boat has %s = %v, want crew boats left as they were", key, v)
		}
	}
}
