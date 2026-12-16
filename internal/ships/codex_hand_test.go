// Handing a Codex ship to Commodore: its thread is resumed, or the hand is refused with the ship left running.
package ships

import (
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/config"
	"github.com/jbuffin/admiral/internal/launcher"
	"github.com/jbuffin/admiral/internal/testexe"
)

const handThread = "01a1cc45-4c41-7913-b762-947f749d8821"

type codexHandRig struct {
	*handRig
	codexHome string
}

// newCodexHandRig is a live Codex ship, saltpaw, in a fleet with Commodore installed for Codex and no conversation yet.
func newCodexHandRig(t *testing.T) *codexHandRig {
	t.Helper()
	r := newWakeRig(t, 0)
	run := func(args ...string) {
		if out, err := exec.Command("git", append([]string{"-C", r.checkout}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	if err := os.RemoveAll(filepath.Join(r.checkout, ".git")); err != nil {
		t.Fatal(err)
	}
	run("init", "-q")
	run("remote", "add", "origin", "https://github.com/acme/widgets.git")

	codexHome, userHome := t.TempDir(), t.TempDir()
	writeRef(t, filepath.Join(codexHome, "skills", "commodore", "SKILL.md"), "---\nname: commodore\ndescription: plan a campaign\n---\n")
	fleet := &r.s.Launcher.Config().Fleets[0]
	dock := config.Harness{Name: "codex", Executable: fleet.Harnesses[0].Executable, Found: true,
		Env: map[string]string{"CODEX_HOME": codexHome, "HOME": userHome}}
	fleet.Harnesses = append(fleet.Harnesses, dock)
	if _, ok := launcher.CommodoreInvocation(dock, r.checkout); !ok {
		t.Fatal("the rig's Codex dock has no Commodore")
	}
	// Stands in for `admiral codex-pane --socket S -- <codex> <args…>`, so the fake harness records Codex's own argv.
	bin := filepath.Join(r.home, "bin")
	if err := os.MkdirAll(bin, 0o700); err != nil {
		t.Fatal(err)
	}
	testexe.Write(t, filepath.Join(bin, "admiral"), "#!/bin/sh\nshift 4\nexec \"$@\"\n")

	_, lerr := r.s.LaunchOrder(launcher.Request{Fleet: "work", Harness: "codex", Dir: r.checkout, Name: "Saltpaw",
		Session: "saltpaw", Prompt: "go", Skill: launcher.Skill{Kind: "none"}, Issues: []string{handIssue}, Resources: []string{"phone"}})
	if lerr != nil {
		t.Fatalf("LaunchOrder = %v", lerr)
	}
	r.started(t, 1)
	mux := http.NewServeMux()
	r.s.Routes(mux)
	return &codexHandRig{handRig: &handRig{&nextRig{wakeRig: r, mux: mux}}, codexHome: codexHome}
}

// prompted is what the ship's first prompt leaves: a rollout, the hook's path to it and the recorded thread.
func (r *codexHandRig) prompted(t *testing.T, thread string) {
	t.Helper()
	path := filepath.Join(r.codexHome, "sessions", "2026", "11", "12", "rollout-2026-11-12T10-00-00-"+thread+".jsonl")
	line, err := json.Marshal(map[string]any{"type": "session_meta", "payload": map[string]any{"id": thread, "cwd": r.checkout}})
	if err != nil {
		t.Fatal(err)
	}
	writeRef(t, path, string(line)+"\n")
	r.setPaneOption(t, "@admiral-transcript", "1 launch "+path)
	if err := r.s.State.SetCodexThread("saltpaw", r.options(t, "saltpaw")["launched"], thread); err != nil {
		t.Fatal(err)
	}
}

// stillRunsAsLaunched asserts a refused hand left the ship on its first start.
func (r *codexHandRig) stillRunsAsLaunched(t *testing.T) {
	t.Helper()
	if o := r.options(t, "saltpaw"); o["harness"] != "codex" || o["skill-kind"] == "commodore" {
		t.Errorf("options = %v, want the Codex ship as it was launched", o)
	}
	if _, err := os.Stat(filepath.Join(r.rec, "argv-2")); err == nil {
		t.Error("a refused hand started the harness again")
	}
}

func TestHandToCommodoreRelaunchesACodexShipResumingItsThread(t *testing.T) {
	t.Parallel()
	r := newCodexHandRig(t)
	r.prompted(t, handThread)
	writeRef(t, r.queue(t, `{"kind":"issue"}`), "https://github.com/Acme/Widgets/issues/9\n")
	r.endTurn(t)

	argv, _ := r.started(t, 2)
	if len(argv) < 2 || argv[0] != "resume" || argv[1] != handThread {
		t.Errorf("relaunch argv = %q, want it to begin resume %s", argv, handThread)
	}
	if i := slices.Index(argv, `tui.resume_cwd="session"`); i < 1 || argv[i-1] != "-c" {
		t.Errorf("relaunch argv = %q, want -c tui.resume_cwd=\"session\"", argv)
	}
	if last := argv[len(argv)-1]; !strings.Contains(last, "commodore") || !strings.Contains(last, "https://github.com/Acme/Widgets/issues/9") {
		t.Errorf("relaunch prompt = %q, want Commodore started on the filed issue", last)
	}
	waitUntil(t, "the ship relaunched as Commodore", func() bool { return r.options(t, "saltpaw")["skill-kind"] == "commodore" })
	if o := r.options(t, "saltpaw"); o["harness"] != "codex" {
		t.Errorf("relaunched options = %v, want a Codex ship", o)
	}
}

func TestHandToCommodoreRefusesACodexShipBeforeItsFirstPrompt(t *testing.T) {
	t.Parallel()
	r := newCodexHandRig(t)
	r.turn(t, "needs_you", "stop")
	msg := r.wantRefusedBeforeAnySideEffect(t, r.hand("saltpaw", `{"kind":"issue"}`), http.StatusConflict)
	if !strings.Contains(msg, "no conversation to resume yet") {
		t.Errorf("refusal = %q, want it to say there is no conversation to resume yet", msg)
	}
	r.stillRunsAsLaunched(t)
}

func TestHandToCommodoreCallsACodexShipWhoseThreadHasNoRolloutUnprompted(t *testing.T) {
	t.Parallel()
	r := newCodexHandRig(t)
	if err := r.s.State.SetCodexThread("saltpaw", r.options(t, "saltpaw")["launched"], handThread); err != nil {
		t.Fatal(err)
	}
	r.turn(t, "needs_you", "stop")
	msg := r.wantRefusedBeforeAnySideEffect(t, r.hand("saltpaw", `{"kind":"issue"}`), http.StatusConflict)
	if !strings.Contains(msg, "no conversation to resume yet") {
		t.Errorf("refusal = %q, want it to say there is no conversation to resume yet", msg)
	}
	r.stillRunsAsLaunched(t)
}

func TestHandToCommodoreDoesNotCallAPromptedCodexShipUnpromptedWhenItCannotBindIt(t *testing.T) {
	t.Parallel()
	const other = "01a1cc45-4c41-7913-b762-947f749d8822"
	for name, unbind := range map[string]func(*codexHandRig){
		// The hook's path names another thread than the recorded one.
		"a recorded thread the hook does not name": func(r *codexHandRig) {
			r.prompted(t, other)
			path := filepath.Join(r.codexHome, "sessions", "2026", "11", "12", "rollout-2026-11-12T10-00-00-"+other+".jsonl")
			r.prompted(t, handThread)
			r.setPaneOption(t, "@admiral-transcript", "1 launch "+path)
		},
		// No thread is recorded and a search finds two, so neither is the ship's for certain.
		"two rollouts and no recorded thread": func(r *codexHandRig) {
			for _, id := range []string{handThread, other} {
				path := filepath.Join(r.codexHome, "sessions", "2099", "01", "01", "rollout-2099-01-01T10-00-00-"+id+".jsonl")
				writeRef(t, path, `{"type":"session_meta","payload":{"id":"`+id+`","cwd":"`+r.checkout+`","timestamp":"2099-01-01T10:00:00Z"}}`+"\n")
				r.setPaneOption(t, "@admiral-transcript", "1 startup "+path)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newCodexHandRig(t)
			unbind(r)
			r.turn(t, "needs_you", "stop")
			msg := r.wantRefusedBeforeAnySideEffect(t, r.hand("saltpaw", `{"kind":"issue"}`), http.StatusConflict)
			if !strings.Contains(msg, "can't tell which conversation") || strings.Contains(msg, "first prompt") {
				t.Errorf("refusal = %q, want it to say Admiral can't tell which conversation is the ship's", msg)
			}
			r.stillRunsAsLaunched(t)
		})
	}
}

func TestHandToCommodoreRefusesACodexShipWhoseRisksNobodyAccepted(t *testing.T) {
	t.Parallel()
	for name, accepted := range map[string]func(string, string) (string, bool, error){
		"an acceptance that does not count": func(string, string) (string, bool, error) { return "darwin", false, nil },
		"no way to read an acceptance":      nil,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newCodexHandRig(t)
			r.prompted(t, handThread)
			r.turn(t, "needs_you", "stop")
			r.s.RiskAccepted = accepted
			rec := r.hand("saltpaw", `{"kind":"issue"}`)
			r.wantRefusedBeforeAnySideEffect(t, rec, http.StatusConflict)
			var body map[string]string
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
				t.Fatalf("body = %s: %v", rec.Body, err)
			}
			if body["cause"] != "risk_unaccepted" || body["fleet"] != "work" || body["harness"] != "codex" || body["platform"] == "" {
				t.Errorf("body = %v, want cause risk_unaccepted for codex in work with a platform", body)
			}
			r.stillRunsAsLaunched(t)
		})
	}
}
