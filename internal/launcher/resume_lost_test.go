// Resuming a lost ship: the request a launch record turns into, and whether it can be made.
package launcher

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const lostConversation = "0b6f3a52-4c1e-4f9a-9d2b-7a1c5e8f4b21"

// relaunch is first's own request again, resuming the given conversation.
func relaunch(first Request, out *Launched, id string) Request {
	first.Session, first.Name = out.Session, out.Options["name"]
	first.ResumeConversation, first.KeepShipFiles = id, true
	first.Context, first.Before = "", nil
	return first
}

func transcriptFile(t *testing.T, path string) {
	t.Helper()
	mustMkdir(t, filepath.Dir(path))
	writeFile(t, path, "{}\n")
}

func claudeTranscript(t *testing.T, configDir, cwd string) {
	t.Helper()
	// Claude Code names the project folder after the directory with its symlinks resolved.
	cwd = resolvedDir(cwd)
	transcriptFile(t, filepath.Join(configDir, "projects", ProjectSlug(cwd), lostConversation+".jsonl"))
}

func TestAResumeFromARecordPassesTheConversationToEachHarness(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		harness, id string
		want        []string
	}{
		{"claude", lostConversation, []string{"--resume", lostConversation}},
		{"codex", codexThread, []string{"resume", codexThread}},
		{"copilot", lostConversation, []string{"--resume", lostConversation}},
	} {
		t.Run(tc.harness, func(t *testing.T) {
			t.Parallel()
			codexHome := t.TempDir()
			p := newPinRig(t, map[string]string{"CODEX_HOME": codexHome})
			codexRolloutFile(t, codexHome, codexThread, p.work)
			p.l.Guidance = func(string) (string, error) { return "GUIDANCE-MARKER", nil }
			first := p.noSkill()
			first.Harness, first.WorkerLaunched = tc.harness, true
			out, err := p.l.Launch(first)
			if err != nil {
				t.Fatalf("Launch: %v", err)
			}
			p.recorded(t, tc.harness)
			p.killSession(t, out.Session)
			if _, err := p.l.Launch(relaunch(first, out, tc.id)); err != nil {
				t.Fatalf("resume: %v", err)
			}
			argv := p.argv(t, tc.harness)
			if strings.Contains(strings.Join(argv, "\n"), "GUIDANCE-MARKER") {
				t.Errorf("argv = %q, want no Guidance added to a Resume", argv)
			}
			i := slices.Index(argv, tc.want[0])
			if i < 0 || i+1 >= len(argv) || argv[i+1] != tc.want[1] {
				t.Errorf("argv = %q, want %q followed by the recorded conversation", argv, tc.want[0])
			}
		})
	}
}

func TestAResumeOfAWorktreeShipRunsInItsWorktreeOnTheSameConversation(t *testing.T) {
	t.Parallel()
	p, _, _ := worktreeRig(t)
	first := p.noSkill()
	out, err := p.l.Launch(first)
	if err != nil {
		t.Fatalf("Launch: %v", err)
	}
	env := p.recorded(t, "claude")
	cwd := env["PWD"]
	claudeTranscript(t, env["CLAUDE_CONFIG_DIR"], cwd)
	p.killSession(t, out.Session)

	if _, err := p.l.Launch(relaunch(first, out, lostConversation)); err != nil {
		t.Fatalf("resume: %v", err)
	}
	if got := p.cwd(t); !samePath(t, got, cwd) {
		t.Errorf("resumed cwd = %s, want the ship's worktree %s", got, cwd)
	}
	argv := readNul(t, filepath.Join(p.rec, "claude.argv"))
	if i := slices.Index(argv, "--resume"); i < 0 || argv[i+1] != lostConversation {
		t.Errorf("argv = %q, want --resume with the recorded conversation", argv)
	}
}

func TestTheResumeCheckWantsTheTranscriptWhereTheRelaunchWillRun(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, harness, id string
		write             func(t *testing.T, p *pinRig, env map[string]string, worktree string)
		missing           bool
	}{
		{name: "claude with its transcript", harness: "claude", id: lostConversation,
			write: func(t *testing.T, p *pinRig, env map[string]string, _ string) {
				claudeTranscript(t, env["CLAUDE_CONFIG_DIR"], p.work)
			}},
		{name: "claude without it", harness: "claude", id: lostConversation, missing: true},
		{name: "claude with it under another directory", harness: "claude", id: lostConversation, missing: true,
			write: func(t *testing.T, p *pinRig, env map[string]string, _ string) {
				claudeTranscript(t, env["CLAUDE_CONFIG_DIR"], t.TempDir())
			}},
		{name: "copilot with its events", harness: "copilot", id: lostConversation,
			write: func(t *testing.T, p *pinRig, env map[string]string, _ string) {
				transcriptFile(t, filepath.Join(env["COPILOT_HOME"], "session-state", lostConversation, "events.jsonl"))
			}},
		{name: "copilot without them", harness: "copilot", id: lostConversation, missing: true},
		{name: "codex with its rollout", harness: "codex", id: codexThread,
			write: func(t *testing.T, p *pinRig, env map[string]string, _ string) {
				codexRolloutFile(t, env["CODEX_HOME"], codexThread, p.work)
			}},
		{name: "codex without it", harness: "codex", id: codexThread, missing: true},
		{name: "claude worktree ship, transcript under the worktree", harness: "claude", id: lostConversation,
			write: func(t *testing.T, p *pinRig, env map[string]string, worktree string) {
				claudeTranscript(t, env["CLAUDE_CONFIG_DIR"], worktree)
			}},
		{name: "claude worktree ship, transcript only under the checkout", harness: "claude", id: lostConversation, missing: true,
			write: func(t *testing.T, p *pinRig, env map[string]string, _ string) {
				claudeTranscript(t, env["CLAUDE_CONFIG_DIR"], p.work)
			}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var p *pinRig
			if strings.HasPrefix(tc.name, "claude worktree") {
				p, _, _ = worktreeRig(t)
			} else {
				p = newPinRig(t, map[string]string{"CODEX_HOME": t.TempDir()})
			}
			first := p.noSkill()
			first.Harness = tc.harness
			var ranIn string
			first.Before = func(dir string) error { ranIn = dir; return nil }
			out, err := p.l.Launch(first)
			if err != nil {
				t.Fatalf("Launch: %v", err)
			}
			env := p.recorded(t, tc.harness)
			p.killSession(t, out.Session)
			if tc.write != nil {
				tc.write(t, p, env, ranIn)
			}

			got := p.l.CanResume(relaunch(first, out, tc.id))
			switch {
			case tc.missing && (got == nil || got.Cause != CauseNoConversation):
				t.Errorf("CanResume = %+v, want a refusal with cause %q: the harness has no conversation to resume there", got, CauseNoConversation)
			case !tc.missing && got != nil:
				t.Errorf("CanResume = %+v, want nil: the conversation is there", got)
			}
		})
	}
}

func TestAResumeKeepsTheShipsFilesAndAnyOtherLaunchClearsThem(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		keep bool
	}{{"resume", true}, {"a launch under a reused name", false}} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			p := draftingWorktreeRig(t)
			first := Request{Fleet: "work", Harness: "claude", Dir: p.work, Skill: Skill{Kind: "skill", Name: "wayfinder"}, Text: "draft the campaign", Drafting: true, Context: "CONTEXT-MARKER"}
			out, err := p.l.Launch(first)
			if err != nil {
				t.Fatalf("Launch: %v", err)
			}
			env := p.recorded(t, "claude")
			p.killSession(t, out.Session)
			runCrew, ok := RunCrewDir(p.home, out.Session)
			if !ok {
				t.Fatalf("no run crew directory for %q", out.Session)
			}
			files := map[string]string{
				"report":            env["ADMIRAL_REPORT"],
				"findings":          env["ADMIRAL_FINDINGS"],
				"inbox item":        filepath.Join(env["ADMIRAL_INBOX"], "q-1.json"),
				"context file":      env["ADMIRAL_CONTEXT"],
				"run crew layer":    filepath.Join(runCrew, "scribe.md"),
				"drafting campaign": filepath.Join(p.home, "ships", out.Session, CampaignRefFile),
			}
			for name, path := range files {
				if name != "context file" {
					transcriptFile(t, path)
				}
				if _, err := os.Stat(path); err != nil {
					t.Fatalf("%s before the second launch: %v", name, err)
				}
			}

			req := relaunch(first, out, lostConversation)
			req.KeepShipFiles = tc.keep
			if !tc.keep {
				req.ResumeConversation = ""
			}
			if _, err := p.l.Launch(req); err != nil {
				t.Fatalf("second launch: %v", err)
			}
			got := p.recorded(t, "claude")["ADMIRAL_CONTEXT"]
			for name, path := range files {
				_, err := os.Stat(path)
				if tc.keep && err != nil {
					t.Errorf("%s is gone after a Resume, want it kept: %v", name, err)
				}
				if !tc.keep && !os.IsNotExist(err) {
					t.Errorf("%s is still there after a launch that is not a Resume (%v), want it cleared", name, err)
				}
			}
			want := ""
			if tc.keep {
				want = files["context file"]
			}
			if got != want {
				t.Errorf("ADMIRAL_CONTEXT = %q, want %q", got, want)
			}
		})
	}
}

func TestAResumeKeepsItsRunCrewWhenAPinnedMemberIsGone(t *testing.T) {
	t.Parallel()
	p := newPinRig(t, nil)
	member(t, p.fleet(), "mate", "reviewer", "", "Fleet mate.")
	first := Request{Fleet: "work", Harness: "claude", Dir: p.work, Skill: Skill{Kind: "commodore"}, Crew: []string{"mate"}}
	out, err := p.l.Launch(first)
	if err != nil {
		t.Fatalf("Launch: %v", err)
	}
	env := p.recorded(t, "claude")
	p.killSession(t, out.Session)
	if err := os.Remove(filepath.Join(p.fleet(), "mate.md")); err != nil {
		t.Fatal(err)
	}
	claudeTranscript(t, env["CLAUDE_CONFIG_DIR"], p.work)

	if _, err := p.l.Launch(relaunch(first, out, lostConversation)); err != nil {
		t.Fatalf("resume: %v", err)
	}
	if _, err := os.Stat(filepath.Join(p.home, "run-crew", out.Session, "mate.md")); err != nil {
		t.Errorf("the run layer after the Resume: %v, want the member the ship was launched with", err)
	}
}
