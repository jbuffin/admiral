package launcher

// Resuming a Codex ship's conversation: what is accepted, what is refused and what the harness is given.

import (
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/testexe"

	"github.com/jbuffin/admiral/internal/config"
	"github.com/jbuffin/admiral/internal/standing"
)

const codexThread = "01a1cc45-4c41-7913-b762-947f749d8821"

// codexRolloutFile writes the thread's rollout as Codex lays it out under codexHome.
func codexRolloutFile(t *testing.T, codexHome, id, dir string) string {
	t.Helper()
	p := filepath.Join(codexHome, "sessions", "2026", "11", "12", "rollout-2026-11-12T10-00-00-"+id+".jsonl")
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		t.Fatal(err)
	}
	line := `{"type":"session_meta","payload":{"id":"` + id + `","cwd":"` + dir + `","timestamp":"2026-11-12T10:00:00Z"}}` + "\n"
	if err := os.WriteFile(p, []byte(line), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

// codexResume is a work fleet with one Codex dock, and a request to resume codexThread on it.
func codexResume(t *testing.T, dockArgs []string) (cfg *config.Config, codexHome string, req Request) {
	t.Helper()
	codexHome, work := t.TempDir(), t.TempDir()
	dock := config.Harness{Name: "codex", Executable: testexe.Program(), Found: true, Args: dockArgs, Env: map[string]string{"CODEX_HOME": codexHome}}
	cfg = &config.Config{Fleets: []config.Fleet{{Key: "work", Name: "Work", SearchRoots: []string{work}, Harnesses: []config.Harness{dock}}}}
	return cfg, codexHome, Request{Fleet: "work", Harness: "codex", Dir: work, Skill: Skill{Kind: "none"}, ResumeConversation: codexThread}
}

func wantResumeRefused(t *testing.T, cfg *config.Config, req Request, why ...string) {
	t.Helper()
	_, err := CheckSpec(cfg, t.TempDir(), req)
	if err == nil || err.Status != http.StatusBadRequest {
		t.Errorf("CheckSpec = %v, want a 400", err)
		return
	}
	if !slices.ContainsFunc(why, func(w string) bool { return strings.Contains(strings.ToLower(err.Msg), w) }) {
		t.Errorf("CheckSpec = %q, want it to name one of %q", err.Msg, why)
	}
}

func TestACodexResumeNeedsTheThreadsRolloutUnderTheDocksHome(t *testing.T) {
	t.Parallel()
	t.Run("accepted with a rollout", func(t *testing.T) {
		cfg, codexHome, req := codexResume(t, nil)
		codexRolloutFile(t, codexHome, codexThread, req.Dir)
		if _, err := CheckSpec(cfg, t.TempDir(), req); err != nil {
			t.Errorf("CheckSpec = %v, want the Codex resume accepted", err)
		}
	})
	t.Run("no rollout", func(t *testing.T) {
		cfg, _, req := codexResume(t, nil)
		wantResumeRefused(t, cfg, req, "transcript", "rollout")
	})
	t.Run("another thread's rollout", func(t *testing.T) {
		cfg, codexHome, req := codexResume(t, nil)
		codexRolloutFile(t, codexHome, "01a1cc45-4c41-7913-b762-947f749d8822", req.Dir)
		wantResumeRefused(t, cfg, req, "transcript", "rollout")
	})
	t.Run("a rollout that links out of the home", func(t *testing.T) {
		cfg, codexHome, req := codexResume(t, nil)
		outside := codexRolloutFile(t, t.TempDir(), codexThread, req.Dir)
		day := filepath.Join(codexHome, "sessions", "2026", "11", "12")
		if err := os.MkdirAll(day, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(outside, filepath.Join(day, filepath.Base(outside))); err != nil {
			t.Fatal(err)
		}
		wantResumeRefused(t, cfg, req, "transcript", "rollout")
	})
	t.Run("an id that is not a uuid", func(t *testing.T) {
		cfg, _, req := codexResume(t, nil)
		req.ResumeConversation = "*"
		wantResumeRefused(t, cfg, req, "session id")
	})
}

// Each row has a rollout, so only what the dock or the launch chooses decides.
func TestACodexResumeAndAnAlreadyChosenSession(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name        string
		dock, extra []string
		refused     bool
	}{
		{"nothing chosen", nil, nil, false},
		{"resume leads the dock's args", []string{"resume"}, nil, true},
		{"resume of another id", []string{"resume", "01a1cc45-4c41-7913-b762-947f749d8823"}, nil, true},
		{"fork leads the launch's args", nil, []string{"fork", "x"}, true},
		{"--last in the dock's args", []string{"-m", "gpt-test", "--last"}, nil, true},
		{"--last in the launch's args", nil, []string{"--last"}, true},
		{"resume leads the launch's args after dock args", []string{"-m", "gpt-test"}, []string{"resume", codexThread}, true},
		{"a profile named resume", nil, []string{"-p", "resume"}, false},
		{"a feature named fork", nil, []string{"--enable", "fork"}, false},
		{"--last after -- is a prompt", nil, []string{"--", "--last"}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			cfg, codexHome, req := codexResume(t, c.dock)
			codexRolloutFile(t, codexHome, codexThread, req.Dir)
			req.ExtraArgs = c.extra
			if c.refused {
				wantResumeRefused(t, cfg, req, "already chooses a session")
			} else if _, err := CheckSpec(cfg, t.TempDir(), req); err != nil {
				t.Errorf("CheckSpec = %v, want it accepted", err)
			}
		})
	}
}

func TestACodexResumeWhoseRolloutWentAwayAfterTheCheckIsRefused(t *testing.T) {
	t.Parallel()
	cfg, codexHome, req := codexResume(t, nil)
	rollout := codexRolloutFile(t, codexHome, codexThread, req.Dir)
	if _, err := CheckSpec(cfg, t.TempDir(), req); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(rollout); err != nil {
		t.Fatal(err)
	}
	_, _, err := anchorLaunch(req, cfg.Fleets[0].Harnesses[0], time.Now())
	if err == nil || err.Status != http.StatusBadRequest || !strings.Contains(err.Msg, "no rollout") {
		t.Errorf("anchorLaunch = %v, want the check's refusal for a missing rollout", err)
	}
}

func TestACodexShipInItsOwnCheckoutCannotResume(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name string
		set  func(*Request)
	}{
		{"restricted", func(r *Request) { r.Restricted = standing.Investigate }},
		{"event", func(r *Request) { r.WorkerLaunched, r.EventText = true, "an event" }},
		{"promoted", func(r *Request) { r.StartFrom = &StartFrom{Clone: "c", Branch: "b"} }},
	} {
		t.Run(c.name, func(t *testing.T) {
			cfg, codexHome, req := codexResume(t, nil)
			codexRolloutFile(t, codexHome, codexThread, req.Dir)
			c.set(&req)
			wantResumeRefused(t, cfg, req, "cannot resume a conversation")
		})
	}
}

func TestAResumedCodexShipRunsResumeOnTheThreadBeforeItsOtherArguments(t *testing.T) {
	t.Parallel()
	l, work, argv := recordingLauncher(t, "codex")
	codexHome := t.TempDir()
	dock := &l.Config().Fleets[0].Harnesses[0]
	dock.Env, dock.Args = map[string]string{"CODEX_HOME": codexHome}, []string{"--search"}
	rollout := codexRolloutFile(t, codexHome, codexThread, work)

	out, err := l.Launch(Request{Fleet: "work", Harness: "codex", Dir: work, Skill: Skill{Kind: "none"}, Text: "go on", ResumeConversation: codexThread})
	if err != nil {
		t.Fatal(err)
	}
	got := argv()
	if len(got) < 3 || got[0] != "resume" || got[1] != codexThread || got[2] != "--search" {
		t.Errorf("argv %q, want resume %s and then the dock's args", got, codexThread)
	}
	if i := slices.Index(got, `tui.resume_cwd="session"`); i < 1 || got[i-1] != "-c" {
		t.Errorf(`argv %q, want -c tui.resume_cwd="session"`, got)
	}
	opt, oerr := l.server().ReadPaneOption(t.Context(), "="+out.Session+":", "transcript")
	if oerr != nil || !strings.HasSuffix(opt, " launch "+rollout) {
		t.Errorf("@admiral-transcript = %q, %v; want the resumed rollout %s", opt, oerr, rollout)
	}
}

func TestANewCodexShipIsNotToldToResume(t *testing.T) {
	t.Parallel()
	l, work, argv := recordingLauncher(t, "codex")
	l.Config().Fleets[0].Harnesses[0].Env = map[string]string{"CODEX_HOME": t.TempDir()}
	if _, err := l.Launch(Request{Fleet: "work", Harness: "codex", Dir: work, Skill: Skill{Kind: "none"}}); err != nil {
		t.Fatal(err)
	}
	if got := argv(); slices.Contains(got, "resume") || slices.Contains(got, `tui.resume_cwd="session"`) {
		t.Errorf("argv %q, want neither resume nor tui.resume_cwd", got)
	}
}
