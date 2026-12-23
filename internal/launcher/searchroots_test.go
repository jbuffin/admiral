package launcher

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/standing"
)

// A ship learns its fleet's search roots and clone root from its env and, when Admiral makes its worktree, from the launch text.

const (
	rootsVar = "ADMIRAL_SEARCH_ROOTS"
	cloneVar = "ADMIRAL_CLONE_ROOT"
	section  = "## Other repositories"

	prFetchText  = "git fetch origin pull/N/head"
	prDetachText = "git switch --detach FETCH_HEAD"
	prPushText   = "git push origin HEAD:<branch>"
)

var staleRoots = map[string]string{rootsVar: "/stale/roots", cloneVar: "/stale/clone"}

func TestAShipsEnvNamesItsFleetsSearchRootsAndCloneRootInPlaceOfAStaleDockValue(t *testing.T) {
	t.Parallel()
	p := newPinRig(t, staleRoots)
	clone := filepath.Join(filepath.Dir(p.work), "clones")
	p.l.Config().Fleets[0].CloneRoot = clone
	if _, err := p.l.Launch(p.justRequest()); err != nil {
		t.Fatalf("Launch: %v", err)
	}
	env := p.recorded(t, "claude")
	if want := p.work + string(os.PathListSeparator) + clone; env[rootsVar] != want {
		t.Errorf("%s = %q, want %q", rootsVar, env[rootsVar], want)
	}
	if env[cloneVar] != clone {
		t.Errorf("%s = %q, want %q", cloneVar, env[cloneVar], clone)
	}
}

func TestAShipOfAFleetWithNoCloneRootCloneRootIsItsFirstSearchRoot(t *testing.T) {
	t.Parallel()
	p := newPinRig(t, nil)
	if _, err := p.l.Launch(p.justRequest()); err != nil {
		t.Fatalf("Launch: %v", err)
	}
	env := p.recorded(t, "claude")
	if env[rootsVar] != p.work {
		t.Errorf("%s = %q, want %q", rootsVar, env[rootsVar], p.work)
	}
	if env[cloneVar] != p.work {
		t.Errorf("%s = %q, want the first search root %q", cloneVar, env[cloneVar], p.work)
	}
}

func TestARestrictedShipGetsNeitherTheSearchRootsNorTheCloneRoot(t *testing.T) {
	t.Parallel()
	p := newPinRig(t, staleRoots)
	_, _, _, env := p.mustRestricted(t, standing.DraftFix)
	for _, name := range []string{rootsVar, cloneVar} {
		if v, ok := env[name]; ok {
			t.Errorf("a restricted ship has %s=%q", name, v)
		}
	}
}

func TestACrewBoatKeepsItsShipsSearchRootsAndCloneRootWhateverItsDockHolds(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name       string
		harness    string
		bareBoatDk bool
	}{
		{"its dock holds stale values", "claude", false},
		{"only its ship's dock holds stale values", "codex", true},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			p := newPinRig(t, staleRoots)
			ship, err := p.l.Launch(p.justRequest())
			if err != nil {
				t.Fatalf("Launch: %v", err)
			}
			p.allowGates()
			p.recorded(t, "claude") // the ship's own record; the next one is the boat's
			if c.bareBoatDk {
				for _, h := range p.l.Config().Fleets[0].Harnesses {
					if h.Name == c.harness {
						delete(h.Env, rootsVar)
						delete(h.Env, cloneVar)
					}
				}
			}
			if err := p.l.LaunchCrew(CrewRequest{Session: ship.Session, Name: "boat", Harness: c.harness, Dir: p.work, Prompt: "go"}); err != nil {
				t.Fatalf("LaunchCrew: %v", err)
			}
			env := p.recorded(t, c.harness)
			if env[rootsVar] != p.work {
				t.Errorf("the boat's %s = %q, want its ship's %q", rootsVar, env[rootsVar], p.work)
			}
			if env[cloneVar] != p.work {
				t.Errorf("the boat's %s = %q, want its ship's %q", cloneVar, env[cloneVar], p.work)
			}
		})
	}
}

// hasWorktreePath accepts the worktree's path as the home spells it or with symlinks resolved.
func hasWorktreePath(t *testing.T, text, home, session string) bool {
	t.Helper()
	path := filepath.Join(home, "worktrees", session)
	if strings.Contains(text, path) {
		return true
	}
	real, err := filepath.EvalSymlinks(path)
	return err == nil && strings.Contains(text, real)
}

func TestAQuickShipsLaunchTextTellsItToLookInTheSearchRootsThenWorktreeThenCloneOnlyIfNoneExists(t *testing.T) {
	t.Parallel()
	p, _, _ := worktreeRig(t)
	req := p.noSkill()
	req.Text = "ship the fix"
	out, err := p.l.Launch(req)
	if err != nil {
		t.Fatalf("Launch: %v", err)
	}
	text := p.lastArg(t)
	if !strings.HasPrefix(text, "ship the fix") {
		t.Errorf("launch text = %q, want the request's text first", text)
	}
	if strings.Count(text, section) != 1 {
		t.Fatalf("launch text = %q, want one %q section", text, section)
	}
	got := text[strings.Index(text, section):]
	for _, want := range []string{"$ADMIRAL_SEARCH_ROOTS", "git worktree add", "admiral/" + out.Session, "$ADMIRAL_CLONE_ROOT"} {
		if !strings.Contains(got, want) {
			t.Errorf("section = %q, want it to contain %q", got, want)
		}
	}
	if !strings.Contains(got, "you made it earlier in this voyage, work in it; do not make it again") {
		t.Errorf("section = %q, want the ship's own branch or path reused", got)
	}
	if !strings.Contains(got, "did not make it, it belongs to another ship: never reuse, reset or delete it; stop and say so") {
		t.Errorf("section = %q, want one the ship did not make left to its owner", got)
	}
	if !strings.Contains(got, "'"+filepath.Join(filepath.Dir(strings.TrimSpace(got[strings.Index(got, "worktree Admiral made at ")+len("worktree Admiral made at "):strings.Index(got, ". The directory")])), out.Session)+"-<repo>'") {
		t.Errorf("section = %q, want the second worktree's path quoted", got)
	}
	if strings.Index(got, "$ADMIRAL_SEARCH_ROOTS") > strings.Index(got, "$ADMIRAL_CLONE_ROOT") {
		t.Errorf("section = %q, want the search roots before the clone root", got)
	}
	if !hasWorktreePath(t, got, p.home, out.Session) {
		t.Errorf("section = %q, want the ship's worktree path under %s", got, filepath.Join(p.home, "worktrees"))
	}
}

func TestADraftingShipsLaunchTextHasTheOtherRepositoriesSection(t *testing.T) {
	t.Parallel()
	p := githubRig(t, "https://github.com/acme/api.git")
	skill := filepath.Join(p.work, ".claude", "skills", "wayfinder")
	mustMkdir(t, skill)
	putFile(t, filepath.Join(skill, "SKILL.md"), "---\nname: wayfinder\n---\n")
	out, _, text, _ := launchedDrafting(t, p, Request{Fleet: "work", Harness: "claude", Dir: p.work, Skill: Skill{Kind: "skill", Name: "wayfinder"}, Text: "draft", Drafting: true})
	if !strings.Contains(text, section) {
		t.Errorf("a drafting ship's launch text = %q, want a %q section", text, section)
	}
	if !strings.Contains(text, "admiral/"+out.Session) {
		t.Errorf("a drafting ship's launch text = %q, want its session %s", text, out.Session)
	}
	wantPRGuidance(t, text)
}

// wantPRGuidance reports each of the existing-pull-request commands the launch text lacks.
func wantPRGuidance(t *testing.T, text string) {
	t.Helper()
	for _, want := range []string{prFetchText, prDetachText, prPushText} {
		if !strings.Contains(text, want) {
			t.Errorf("launch text = %q, want it to contain %q", text, want)
		}
	}
}

// wantNoPRGuidance reports any pull request command in the launch text.
func wantNoPRGuidance(t *testing.T, text string) {
	t.Helper()
	for _, no := range []string{"pull/N/head", "FETCH_HEAD", "HEAD:<branch>"} {
		if strings.Contains(text, no) {
			t.Errorf("launch text = %q, want no pull request guidance (found %q)", text, no)
		}
	}
}

// githubControl launches a GitHub worktree ship, so a test of who gets no guidance also shows that someone does.
func githubControl(t *testing.T, p *pinRig) {
	t.Helper()
	req := p.noSkill()
	req.Text = "ship the fix"
	if _, err := p.l.Launch(req); err != nil {
		t.Fatalf("control Launch: %v", err)
	}
	wantPRGuidance(t, p.lastArg(t))
}

func TestAGitHubWorktreeShipsLaunchTextSaysHowToReviewOrChangeAnExistingPullRequest(t *testing.T) {
	t.Parallel()
	p := githubRig(t, "https://github.com/acme/api.git")
	req := p.noSkill()
	req.Text = "ship the fix"
	if _, err := p.l.Launch(req); err != nil {
		t.Fatalf("Launch: %v", err)
	}
	text := p.lastArg(t)
	wantPRGuidance(t, text)
	for _, cmd := range []string{prFetchCommand, prDetachCommand, prPushCommand} {
		if cmd == "" || !strings.Contains(text, cmd) {
			t.Errorf("launch text = %q, want it built from the command %q", text, cmd)
		}
	}
	for _, want := range []string{"gh pr checkout", "another worktree", "in origin", "isCrossRepository is false", "default branch"} {
		if !strings.Contains(text, want) {
			t.Errorf("launch text = %q, want it to contain %q", text, want)
		}
	}
	for _, no := range []string{"--force", "worktree remove", "worktree move"} {
		if strings.Contains(text, no) {
			t.Errorf("launch text = %q, want it never to suggest %q", text, no)
		}
	}
}

func TestAChatQuickShipsPullRequestGuidanceComesBeforeItsClosingSteps(t *testing.T) {
	t.Parallel()
	p := githubRig(t, "https://github.com/acme/api.git")
	if _, err := p.l.Launch(p.chatLaunch()); err != nil {
		t.Fatalf("Launch: %v", err)
	}
	text := p.lastArg(t)
	guidance, steps := strings.Index(text, prFetchText), strings.Index(text, "## Closing steps")
	if guidance < 0 || steps < 0 || guidance > steps {
		t.Errorf("launch text = %q, want the pull request guidance and then the closing steps", text)
	}
}

func TestALocalOnlyWorktreeShipGetsTheOtherRepositoriesSectionWithNoPullRequestGuidance(t *testing.T) {
	for _, c := range []struct {
		name string
		rig  func(t *testing.T) *pinRig
	}{
		{"no origin", func(t *testing.T) *pinRig { return newLocalRig(t, "", "main").pinRig }},
		{"a non-GitHub origin", func(t *testing.T) *pinRig { return githubRig(t, "https://gitlab.com/acme/api.git") }},
	} {
		t.Run(c.name, func(t *testing.T) {
			githubControl(t, githubRig(t, "https://github.com/acme/api.git"))
			p := c.rig(t)
			req := p.noSkill()
			req.Text = "ship the fix"
			if _, err := p.l.Launch(req); err != nil {
				t.Fatalf("Launch: %v", err)
			}
			text := p.lastArg(t)
			if !strings.Contains(text, section) {
				t.Errorf("launch text = %q, want a %q section", text, section)
			}
			wantNoPRGuidance(t, text)
		})
	}
}

func TestALaunchThatMakesNoWorktreeOrIsNotAdmiralsTextGetsNoOtherRepositoriesSection(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name  string
		build func(p *pinRig) Request
	}{
		{"a scout", func(p *pinRig) Request { return p.scoutRequest(p.work) }},
		{"a skill ship that is not drafting", func(p *pinRig) Request {
			r := p.noSkill()
			r.Skill, r.Text = Skill{Kind: "commodore"}, "plan it"
			return r
		}},
		{"a launch that sets its own prompt", func(p *pinRig) Request {
			r := p.noSkill()
			r.Prompt = "carry on"
			return r
		}},
		{"a bare launch", func(p *pinRig) Request {
			r := p.noSkill()
			r.Bare = true
			return r
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			p := githubRig(t, "https://github.com/acme/api.git")
			githubControl(t, p)
			p.allowGates()
			if _, err := p.l.Launch(c.build(p)); err != nil {
				t.Fatalf("Launch: %v", err)
			}
			text := p.lastArg(t)
			if strings.Contains(text, section) {
				t.Errorf("launch text = %q, want no %q section", text, section)
			}
			wantNoPRGuidance(t, text)
		})
	}
}

func TestAQuickShipInAFleetWhoseWorktreeIsNotMadeGetsNoOtherRepositoriesSection(t *testing.T) {
	t.Parallel()
	p := githubRig(t, "https://github.com/acme/api.git")
	githubControl(t, p)
	p.l.Worktrees = nil // no worktree seam: the ship runs in the request's dir
	req := p.noSkill()
	req.Text = "ship the fix"
	if _, err := p.l.Launch(req); err != nil {
		t.Fatalf("Launch: %v", err)
	}
	text := p.lastArg(t)
	if strings.Contains(text, section) {
		t.Errorf("launch text = %q, want no %q section when no worktree was made", text, section)
	}
	wantNoPRGuidance(t, text)
}

func TestARelaunchInItsExistingWorktreeGetsNoOtherRepositoriesSection(t *testing.T) {
	t.Parallel()
	p := githubRig(t, "https://github.com/acme/api.git")
	req := p.noSkill()
	req.Text = "ship the fix"
	first, err := p.l.Launch(req)
	if err != nil {
		t.Fatalf("Launch: %v", err)
	}
	text := p.lastArg(t)
	if !strings.Contains(text, section) {
		t.Fatalf("the first launch's text = %q, want the section a relaunch must not repeat", text)
	}
	wantPRGuidance(t, text)
	p.killSession(t, first.Session)
	again := p.noSkill()
	again.Text, again.Session, again.Name = "ship the fix", first.Session, first.Options["name"]
	if _, err := p.l.Launch(again); err != nil {
		t.Fatalf("relaunch: %v", err)
	}
	later := p.lastArg(t)
	if strings.Contains(later, section) {
		t.Errorf("a relaunch's launch text = %q, want no %q section: it reuses the worktree", later, section)
	}
	wantNoPRGuidance(t, later)
}

func TestARelaunchOfALostShipInItsWorktreeKeepsTheOtherRepositoriesSection(t *testing.T) {
	t.Parallel()
	p := githubRig(t, "https://github.com/acme/api.git")
	req := p.noSkill()
	req.Text = "ship the fix"
	first, err := p.l.Launch(req)
	if err != nil {
		t.Fatalf("Launch: %v", err)
	}
	p.killSession(t, first.Session)
	again := p.noSkill()
	again.Text, again.Session, again.Name = "ship the fix", first.Session, first.Options["name"]
	again.RelaunchOf = time.Now()
	if _, err := p.l.Launch(again); err != nil {
		t.Fatalf("relaunch: %v", err)
	}
	later := p.lastArg(t)
	if !strings.Contains(later, section) {
		t.Errorf("the relaunch's text = %q, want the %q section: it is a new conversation", later, section)
	}
	wantPRGuidance(t, later)
}

func TestARelaunchOfAHandedShipIsSentNoOtherRepositoriesSection(t *testing.T) {
	t.Parallel()
	p := githubRig(t, "https://github.com/acme/api.git")
	first, err := p.l.Launch(p.noSkill())
	if err != nil {
		t.Fatalf("Launch: %v", err)
	}
	p.killSession(t, first.Session)
	again := p.noSkill()
	again.Text, again.Session, again.Name = "ship the fix", first.Session, first.Options["name"]
	again.Handed, again.RelaunchOf = true, time.Now()
	if _, err := p.l.Launch(again); err != nil {
		t.Fatalf("relaunch: %v", err)
	}
	if later := p.lastArg(t); strings.Contains(later, section) {
		t.Errorf("the relaunch's text = %q, want no %q section: the hand sent none", later, section)
	}
}

func TestARefusedOverLongOrderLeavesNoBranchAndNoWorktree(t *testing.T) {
	t.Parallel()
	p, _, _ := worktreeRig(t)
	req := p.noSkill()
	req.Text = strings.Repeat("x", 40000)
	if _, err := p.l.Launch(req); err == nil || !strings.Contains(err.Error(), "too long") {
		t.Fatalf("Launch = %v, want the too-long refusal", err)
	}
	if got := git(t, p.work, "branch", "--list", "admiral/*"); got != "" {
		t.Errorf("a refused launch left branches %q in the checkout", got)
	}
	if got := worktreePaths(t, p.work); len(got) != 1 {
		t.Errorf("a refused launch left worktrees %v", got)
	}
}
