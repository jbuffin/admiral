// Switching a dock from loose skills to the harness plugin, against the fake harness and temp folders.
package commodore_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/commodore"
	"github.com/jbuffin/admiral/internal/config"
)

// switchStamp is 2026-12-09T23:15:00Z in a zone behind UTC, so a local-time backup name would differ.
var switchStamp = time.Date(2026, 12, 9, 18, 15, 0, 0, time.FixedZone("behind", -5*3600))

func (r *rig) backupRoot() string { return filepath.Join(r.admiral, "commodore-backup") }

func (r *rig) switcher() commodore.Switch {
	return commodore.Switch{
		Fleet: "home", Dock: r.dock(), BackupRoot: r.backupRoot(), Installer: r.runner(),
		Now: func() time.Time { return switchStamp },
	}
}

func (r *rig) agentsSkills() string   { return filepath.Join(r.home, ".agents", "skills") }
func (r *rig) identitySkills() string { return filepath.Join(r.identity, "skills") }

// looseSkill makes a skill folder holding a SKILL.md and a note that must survive a move.
func looseSkill(t *testing.T, folder, name string) string {
	t.Helper()
	dir := filepath.Join(folder, name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for file, body := range map[string]string{"SKILL.md": "---\nname: " + name + "\ndescription: x\n---\n", "notes.md": "mine " + name} {
		if err := os.WriteFile(filepath.Join(dir, file), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func assertSkillAt(t *testing.T, dir, name string) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, "notes.md"))
	if err != nil || string(b) != "mine "+name {
		t.Errorf("%s: notes.md = %q (%v), want the %s skill there", dir, b, err, name)
	}
}

func assertGone(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Errorf("%s is still there (%v)", path, err)
	}
}

func assertContains(t *testing.T, what, got string, wants ...string) {
	t.Helper()
	for _, w := range wants {
		if !strings.Contains(got, w) {
			t.Errorf("%s = %q, want it to contain %q", what, got, w)
		}
	}
}

func TestSwitchBacksUpThePackagesLooseSkillsAndInstallsThePlugin(t *testing.T) {
	r := newRig(t, "claude")
	commodoreDir := looseSkill(t, r.identitySkills(), "commodore")
	// agent-teammates is a link to a checkout elsewhere: the link moves, the checkout does not.
	target := looseSkill(t, r.agentsSkills(), "agent-teammates")
	link := filepath.Join(r.identitySkills(), "agent-teammates")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	mine := looseSkill(t, r.identitySkills(), "mine")
	crew := looseSkill(t, filepath.Join(r.home, ".config", "commodore"), "crew")

	res := r.switcher().Run(context.Background())

	if res.State.State != "ok" || res.Code != "" {
		t.Fatalf("result = %+v, want state ok and no code", res)
	}
	backup := filepath.Join(r.backupRoot(), "home-claude", "20261209T231500Z")
	if res.Backup != backup {
		t.Errorf("backup = %q, want %q", res.Backup, backup)
	}
	assertGone(t, commodoreDir)
	assertGone(t, link)
	assertSkillAt(t, filepath.Join(backup, "identity-skills", "commodore"), "commodore")
	moved := filepath.Join(backup, "identity-skills", "agent-teammates")
	if fi, err := os.Lstat(moved); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Errorf("%s: %v, want the link itself moved", moved, err)
	}
	assertSkillAt(t, target, "agent-teammates")
	assertSkillAt(t, mine, "mine")
	assertSkillAt(t, crew, "crew")
	r.mustDetect("3.5.0")
	steps := strings.Join(res.Steps, "\n")
	assertContains(t, "undo steps", steps,
		"mv "+backup+"/identity-skills/commodore "+r.identitySkills()+"/",
		"mv "+backup+"/identity-skills/agent-teammates "+r.identitySkills()+"/",
		"claude plugin uninstall jasonbuffin@jbuffinskills")
}

func TestSwitchBacksUpBothFoldersACodexDockReads(t *testing.T) {
	r := newRig(t, "codex")
	looseSkill(t, r.agentsSkills(), "commodore")
	looseSkill(t, r.identitySkills(), "agent-teammates")

	res := r.switcher().Run(context.Background())

	if res.State.State != "ok" || res.Code != "" {
		t.Fatalf("result = %+v, want state ok and no code", res)
	}
	backup := filepath.Join(r.backupRoot(), "home-codex", "20261209T231500Z")
	assertSkillAt(t, filepath.Join(backup, "agents-skills", "commodore"), "commodore")
	assertSkillAt(t, filepath.Join(backup, "identity-skills", "agent-teammates"), "agent-teammates")
}

type switchInstaller struct {
	runner *commodore.Runner
	// version is what the fake plugin writes for each action.
	version map[commodore.Action]string
	// fails names the actions the fake harness refuses.
	fails map[commodore.Action]bool
	ran   []commodore.Action
}

func (i *switchInstaller) Run(ctx context.Context, dock config.Harness, a commodore.Action) (string, error) {
	i.ran = append(i.ran, a)
	env := map[string]string{}
	for k, v := range dock.Env {
		env[k] = v
	}
	env["FAKE_PLUGIN_VERSION"] = i.version[a]
	if i.fails[a] {
		env["FAKE_PLUGIN"] = "fail"
	}
	dock.Env = env
	return i.runner.Run(ctx, dock, a)
}

func TestSwitchUpdatesOnceWhenTheInstalledPluginIsOld(t *testing.T) {
	r := newRig(t, "claude")
	looseSkill(t, r.identitySkills(), "commodore")
	inst := &switchInstaller{runner: r.runner(), version: map[commodore.Action]string{commodore.Install: "3.4.0", commodore.Update: "3.5.0"}}
	s := r.switcher()
	s.Installer = inst

	res := s.Run(context.Background())

	if res.State.State != "ok" || res.Code != "" {
		t.Fatalf("result = %+v, want state ok and no code", res)
	}
	if want := []commodore.Action{commodore.Install, commodore.Update}; !reflect.DeepEqual(inst.ran, want) {
		t.Errorf("ran %q, want %q", inst.ran, want)
	}
	r.mustDetect("3.5.0")
}

func TestSwitchMovesNothingWhenThePluginInstallFails(t *testing.T) {
	r := newRig(t, "claude", "FAKE_PLUGIN", "fail")
	dir := looseSkill(t, r.identitySkills(), "commodore")

	res := r.switcher().Run(context.Background())

	if res.Code != commodore.FailCommand {
		t.Fatalf("code = %q, want %q (%+v)", res.Code, commodore.FailCommand, res)
	}
	assertSkillAt(t, dir, "commodore")
	assertGone(t, r.backupRoot())
}

func TestSwitchLeavesALooseCopyInAFolderAnotherFleetReads(t *testing.T) {
	r := newRig(t, "codex")
	dir := looseSkill(t, r.agentsSkills(), "commodore")
	// The other fleet reaches the same folder through a linked HOME.
	linkedHome := filepath.Join(t.TempDir(), "linked-home")
	if err := os.Symlink(r.home, linkedHome); err != nil {
		t.Fatal(err)
	}
	other := r.dock()
	other.Env = map[string]string{"HOME": linkedHome, "CODEX_HOME": filepath.Join(t.TempDir(), "other-identity")}
	s := r.switcher()
	s.Others = []commodore.OtherDock{{FleetName: "Twin", Dock: other}}

	res := s.Run(context.Background())

	if res.Code != "shared-copy" {
		t.Fatalf("code = %q, want shared-copy (%+v)", res.Code, res)
	}
	assertSkillAt(t, dir, "commodore")
	assertContains(t, "message", res.Message, r.agentsSkills(), "Twin", "won't move it from here")
	if len(res.Steps) != 2 {
		t.Fatalf("steps = %q, want two", res.Steps)
	}
	assertContains(t, "first step", res.Steps[0], "mkdir -p "+r.backupRoot(), "mv "+r.agentsSkills()+"/commodore ")
	if strings.Contains(res.Steps[0], r.agentsSkills()+"/agent-teammates") {
		t.Errorf("first step names a skill folder that is not there: %q", res.Steps[0])
	}
	assertContains(t, "second step", res.Steps[1], "Switch to plugin")
}

func TestSwitchLeavesASharedFolderThatDoesNotHoldTheLooseCopy(t *testing.T) {
	r := newRig(t, "codex")
	looseSkill(t, r.identitySkills(), "commodore")
	shared := looseSkill(t, r.agentsSkills(), "agent-teammates")
	other := r.dock()
	other.Env = map[string]string{"HOME": r.home, "CODEX_HOME": filepath.Join(t.TempDir(), "other-identity")}
	s := r.switcher()
	s.Others = []commodore.OtherDock{{FleetName: "Twin", Dock: other}}

	res := s.Run(context.Background())

	if res.State.State != "ok" || res.Code != "" {
		t.Fatalf("result = %+v, want state ok and no code", res)
	}
	assertSkillAt(t, shared, "agent-teammates")
}

func TestSwitchPutsEverythingBackWhenAMoveFails(t *testing.T) {
	r := newRig(t, "claude")
	dirs := map[string]string{}
	for _, n := range []string{"commodore", "agent-teammates"} {
		dirs[n] = looseSkill(t, r.identitySkills(), n)
	}
	moves, failed := 0, ""
	s := r.switcher()
	s.Rename = func(from, to string) error {
		moves++
		if moves == 2 {
			failed = from
			return errors.New("fake disk says no")
		}
		return os.Rename(from, to)
	}

	res := s.Run(context.Background())

	if res.Code != "move-failed" {
		t.Fatalf("code = %q, want move-failed (%+v)", res.Code, res)
	}
	for n, d := range dirs {
		assertSkillAt(t, d, n)
	}
	assertContains(t, "message", res.Message, failed, "fake disk says no", "Nothing was changed")
	steps := strings.Join(res.Steps, "\n")
	assertContains(t, "steps", steps, "mv "+failed+" "+r.backupRoot(), "Switch to plugin")
}

func TestSwitchPutsEverythingBackWhenTheLooseCopyStillWins(t *testing.T) {
	r := newRig(t, "claude")
	commodoreDir := looseSkill(t, r.identitySkills(), "commodore")
	teammates := looseSkill(t, r.identitySkills(), "agent-teammates")
	s := r.switcher()
	// A move of the commodore folder that reports success and leaves it where it is.
	s.Rename = func(from, to string) error {
		if filepath.Base(from) == "commodore" {
			return nil
		}
		return os.Rename(from, to)
	}

	res := s.Run(context.Background())

	if res.Code != "still-loose" {
		t.Fatalf("code = %q, want still-loose (%+v)", res.Code, res)
	}
	assertSkillAt(t, commodoreDir, "commodore")
	assertSkillAt(t, teammates, "agent-teammates")
	assertContains(t, "message", res.Message, commodoreDir, "put everything back")
	assertContains(t, "steps", strings.Join(res.Steps, "\n"), "mv "+commodoreDir+" "+r.backupRoot(), "Switch to plugin")
}

func TestSwitchLeavesACopyThatAnotherFleetsDockLinksTo(t *testing.T) {
	for name, tc := range map[string]struct {
		harness, other, identityVar string
		folder                      func(*rig) string
	}{
		"a Claude dock linking into the shared agents folder": {"codex", "claude", "CLAUDE_CONFIG_DIR", (*rig).agentsSkills},
		"a Copilot dock linking into this identity":           {"claude", "copilot", "COPILOT_HOME", (*rig).identitySkills},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t, tc.harness)
			dir := looseSkill(t, tc.folder(r), "commodore")
			otherHome, otherIdentity := t.TempDir(), t.TempDir()
			link := filepath.Join(otherIdentity, "skills", "commodore")
			if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(dir, link); err != nil {
				t.Fatal(err)
			}
			s := r.switcher()
			s.Others = []commodore.OtherDock{{FleetName: "Work", Dock: config.Harness{Name: tc.other, Env: map[string]string{"HOME": otherHome, tc.identityVar: otherIdentity}}}}

			res := s.Run(context.Background())

			if res.Code != "shared-copy" {
				t.Fatalf("code = %q, want shared-copy (%+v)", res.Code, res)
			}
			assertContains(t, "message", res.Message, "Work")
			assertSkillAt(t, dir, "commodore")
			assertSkillAt(t, link, "commodore")
			assertGone(t, r.backupRoot())
		})
	}
}

// The other fleet's link passes through this dock's own link, which the switch would move.
func TestSwitchLeavesALinkThatAnotherFleetsLinkPassesThrough(t *testing.T) {
	r := newRig(t, "claude")
	target := looseSkill(t, filepath.Join(r.home, "checkout"), "commodore")
	own := filepath.Join(r.identitySkills(), "commodore")
	otherIdentity := t.TempDir()
	link := filepath.Join(otherIdentity, "skills", "commodore")
	for from, to := range map[string]string{own: target, link: own} {
		if err := os.MkdirAll(filepath.Dir(from), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(to, from); err != nil {
			t.Fatal(err)
		}
	}
	s := r.switcher()
	s.Others = []commodore.OtherDock{{FleetName: "Work", Dock: config.Harness{Name: "claude", Env: map[string]string{"HOME": t.TempDir(), "CLAUDE_CONFIG_DIR": otherIdentity}}}}

	res := s.Run(context.Background())

	if res.Code != "shared-copy" {
		t.Fatalf("code = %q, want shared-copy (%+v)", res.Code, res)
	}
	assertSkillAt(t, link, "commodore")
}

func TestAFailedUpdateAfterASwitchStillSaysHowToUndoIt(t *testing.T) {
	r := newRig(t, "claude")
	looseSkill(t, r.identitySkills(), "commodore")
	s := r.switcher()
	s.Installer = &switchInstaller{runner: r.runner(), version: map[commodore.Action]string{commodore.Install: "3.4.0"}, fails: map[commodore.Action]bool{commodore.Update: true}}

	res := s.Run(context.Background())

	if res.Code != commodore.FailCommand {
		t.Fatalf("code = %q, want %q (%+v)", res.Code, commodore.FailCommand, res)
	}
	backup := filepath.Join(r.backupRoot(), "home-claude", "20261209T231500Z")
	if res.Backup != backup {
		t.Errorf("backup = %q, want %q", res.Backup, backup)
	}
	steps := strings.Join(res.Steps, "\n")
	update, undo := strings.Index(steps, "claude plugin update"), strings.Index(steps, "mv "+backup+"/identity-skills/commodore "+r.identitySkills()+"/")
	if update < 0 || undo < update {
		t.Errorf("steps = %q, want the update commands, then the undo", res.Steps)
	}
	if strings.Contains(res.Message, backup) {
		t.Errorf("message = %q, want only what the command said", res.Message)
	}
}

func TestStepsNameTheDocksOwnConfigurationDirectory(t *testing.T) {
	cases := map[string]struct {
		harness, variable, refresh, update, uninstall string
	}{
		"claude":  {"claude", "CLAUDE_CONFIG_DIR", "claude plugin marketplace update jbuffinskills", "claude plugin update jasonbuffin@jbuffinskills", "claude plugin uninstall jasonbuffin@jbuffinskills"},
		"codex":   {"codex", "CODEX_HOME", "codex plugin marketplace upgrade jbuffinskills", "codex plugin add jasonbuffin@jbuffinskills", "codex plugin remove jasonbuffin@jbuffinskills"},
		"copilot": {"copilot", "COPILOT_HOME", "copilot plugin marketplace update jbuffinskills", "copilot plugin update jasonbuffin@jbuffinskills", "copilot plugin uninstall jasonbuffin@jbuffinskills"},
	}
	for name, c := range cases {
		for _, set := range []bool{true, false} {
			which := "bare"
			if set {
				which = "prefixed"
			}
			t.Run(name+"-"+which, func(t *testing.T) {
				// A dock without the variable must not pick one up from whoever runs the tests.
				t.Setenv(c.variable, "")
				r := newRig(t, c.harness)
				prefix := ""
				if set {
					r.identity = filepath.Join(r.home, "my identity")
					r.env[c.variable] = r.identity
					prefix = c.variable + "='" + r.identity + "' "
				} else {
					r.identity = filepath.Join(r.home, "."+c.harness)
					delete(r.env, c.variable)
				}
				looseSkill(t, r.identitySkills(), "commodore")
				s := r.switcher()
				s.Installer = &switchInstaller{runner: r.runner(), version: map[commodore.Action]string{commodore.Install: "3.4.0"}, fails: map[commodore.Action]bool{commodore.Update: true}}

				res := s.Run(context.Background())

				backup := filepath.Join(r.backupRoot(), "home-"+c.harness, "20261209T231500Z")
				want := []string{
					"`" + prefix + c.refresh + "`",
					"`" + prefix + c.update + "`",
					"To undo the switch: `mv " + quoted(backup+"/identity-skills/commodore") + " " + quoted(r.identitySkills()) + "/`",
					"To undo the switch: `" + prefix + c.uninstall + "`",
				}
				if !slices.Equal(res.Steps, want) {
					t.Errorf("steps = %q, want %q", res.Steps, want)
				}
			})
		}
	}
}

// quoted is a path as the steps write it in a shell command.
func quoted(p string) string {
	if strings.Contains(p, " ") {
		return "'" + p + "'"
	}
	return p
}
