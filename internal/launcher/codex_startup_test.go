package launcher

// What a Codex ship is told so no startup prompt takes its first Enter, without touching Codex's config.

import (
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/pelletier/go-toml/v2"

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
