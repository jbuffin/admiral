// On Windows no Codex ship or crew boat starts where its sandbox would be given the profile folder.
package launcher_test

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/launcher"
	"github.com/jbuffin/admiral/internal/testexe"
)

// profileRig is a Windows host whose search root is the user's profile folder.
func profileRig(t *testing.T) (*gateRig, *paneOps) {
	t.Helper()
	r, ops := newPaneRig(t)
	testexe.SetHome(t, r.work)
	launcher.SetProfile(t, r.work)
	launcher.SetHost(r.l, "windows", func(string) bool { return true })
	return r, ops
}

func inCheckout(t *testing.T, r *gateRig) string {
	t.Helper()
	dir := filepath.Join(r.work, "src")
	if err := os.MkdirAll(filepath.Join(dir, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}

func codexShip(r *gateRig) launcher.Request {
	return launcher.Request{Fleet: "harbor", Harness: "codex", Dir: r.work, Text: "go", Skill: launcher.Skill{Kind: "none"}}
}

// refusedFor is the whole refusal of a launch folder, which Launch may respell, or of an argument naming the profile.
func refusedFor(t *testing.T, err error, profile, name string) {
	t.Helper()
	const why = " is your profile folder or holds it, and Codex's sandbox can be given lasting write access to AppData from there. "
	if err == nil {
		t.Fatal("launch = nil, want a refusal")
	}
	got := err.Error()
	if name == "" {
		if !strings.HasPrefix(got, "Codex was not launched: ") || !strings.HasSuffix(got, why+"Use a checkout elsewhere in your profile folder") {
			t.Errorf("refusal = %q", got)
		}
		return
	}
	want := "Codex was not launched: " + profile + " (from " + name + ")" + why + "Remove or change " + name + " in the dock's or the launch's arguments"
	if got != want {
		t.Errorf("refusal = %q, want %q", got, want)
	}
}

func TestAWindowsCodexLaunchThatGivesItTheProfileMakesNothing(t *testing.T) {
	ship := func(r *gateRig, req launcher.Request) error {
		_, err := r.l.Launch(req)
		return err
	}
	boat := func(r *gateRig, dir string, args ...string) error {
		req := r.boat("codex")
		req.Autopilot, req.Dir, req.Args = false, dir, args
		return r.l.LaunchCrew(req)
	}
	from := map[string]string{"a ship's own argument": "--add-dir", "a ship's dock argument": "--cd",
		"a crew boat's argument": "--add-dir", "a crew boat's dock argument": "--add-dir"}
	for name, launch := range map[string]func(t *testing.T, r *gateRig) error{
		"a ship": func(_ *testing.T, r *gateRig) error { return ship(r, codexShip(r)) },
		"a resumed ship": func(t *testing.T, r *gateRig) error {
			const id = "01a1cc45-4c41-7913-b762-947f749d8821"
			dock, _ := r.l.Config().Fleets[0].Harness("codex")
			day := filepath.Join(dock.Env["CODEX_HOME"], "sessions", "2026", "11", "12")
			if err := os.MkdirAll(day, 0o700); err != nil {
				t.Fatal(err)
			}
			line := `{"type":"session_meta","payload":{"id":"` + id + `"}}` + "\n"
			if err := os.WriteFile(filepath.Join(day, "rollout-2026-11-12T10-00-00-"+id+".jsonl"), []byte(line), 0o600); err != nil {
				t.Fatal(err)
			}
			req := codexShip(r)
			req.Text, req.ResumeConversation = "", id
			return ship(r, req)
		},
		"a ship's own argument": func(t *testing.T, r *gateRig) error {
			req := codexShip(r)
			req.Dir, req.ExtraArgs = inCheckout(t, r), []string{"--add-dir", r.work}
			return ship(r, req)
		},
		"a ship's dock argument": func(t *testing.T, r *gateRig) error {
			r.l.Config().Fleets[0].Harnesses[1].Args = []string{"--cd", r.work}
			req := codexShip(r)
			req.Dir = inCheckout(t, r)
			return ship(r, req)
		},
		"a crew boat": func(_ *testing.T, r *gateRig) error { return boat(r, r.work) },
		"a crew boat's argument": func(t *testing.T, r *gateRig) error {
			return boat(r, inCheckout(t, r), "--add-dir", r.work)
		},
		"a crew boat's dock argument": func(t *testing.T, r *gateRig) error {
			r.l.Config().Fleets[0].Harnesses[1].Args = []string{"--add-dir", r.work}
			return boat(r, inCheckout(t, r))
		},
	} {
		t.Run(name, func(t *testing.T) {
			r, ops := profileRig(t)
			err := launch(t, r)
			refusedFor(t, err, r.work, from[name])
			if ops.spec.Command != nil || r.ops.opened != 0 {
				t.Errorf("a refused launch started %q", ops.spec.Command)
			}
			if made, err := os.ReadDir(r.home); err != nil || len(made) != 0 {
				t.Errorf("a refused launch made %v (%v) in the Admiral home", made, err)
			}
		})
	}
}

func TestOnlyWindowsCodexIsKeptOutOfTheProfile(t *testing.T) {
	for name, c := range map[string]struct {
		goos, harness string
		dir           func(t *testing.T, r *gateRig) string
	}{
		"Codex in a checkout inside it": {"windows", "codex", inCheckout},
		"Copilot in the profile":        {"windows", "copilot", nil},
		"Codex on a Mac":                {"darwin", "codex", nil},
	} {
		t.Run(name, func(t *testing.T) {
			r, ops := profileRig(t)
			launcher.SetHost(r.l, c.goos, func(string) bool { return true })
			req := r.boat(c.harness)
			req.Autopilot = false
			if c.dir != nil {
				req.Dir = c.dir(t, r)
			}
			if err := r.l.LaunchCrew(req); err != nil || ops.spec.Command == nil {
				t.Errorf("LaunchCrew = %v, started %q; want the boat started", err, ops.spec.Command)
			}
		})
	}
}

func TestAWindowsCodexCloneLaunchRefusedByItsArgumentsClonesNothing(t *testing.T) {
	for name, c := range map[string]struct{ dock, order []string }{
		"the dock's arguments":  {dock: []string{"--add-dir"}},
		"the order's arguments": {order: []string{"--add-dir"}},
	} {
		t.Run(name, func(t *testing.T) {
			r, _ := profileRig(t)
			fleet := &r.l.Config().Fleets[0]
			fleet.CloneRoot = filepath.Join(t.TempDir(), "clones")
			// No gh on PATH, so a clone that is tried reaches nothing.
			fleet.Env = map[string]string{"PATH": t.TempDir()}
			if c.dock != nil {
				fleet.Harnesses[1].Args = append(c.dock, r.work)
			}
			req := codexShip(r)
			req.Dir, req.Clone = "", true
			if c.order != nil {
				req.ExtraArgs = append(c.order, r.work)
			}
			_, err := r.l.Clone(context.Background(), req, "https://github.com/acme/widgets", "")
			refusedFor(t, err, r.work, "--add-dir")
			if _, err := os.Lstat(fleet.CloneRoot); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("a refused clone made the clone root: %v", err)
			}
		})
	}
}
