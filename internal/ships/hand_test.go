package ships

import (
	"context"
	"fmt"
	"github.com/jbuffin/admiral/internal/config"
	"github.com/jbuffin/admiral/internal/sessionhost/tmuxtest"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/launcher"
	"github.com/jbuffin/admiral/internal/moor"
)

const handIssue = "https://github.com/acme/widgets/issues/3"

// handRig is a live Claude ship, saltpaw, launched from an issue in a checkout whose origin is acme/widgets.
type handRig struct{ *nextRig }

func newHandRig(t *testing.T) *handRig {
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
	_, lerr := r.s.LaunchOrder(launcher.Request{Fleet: "work", Harness: "claude", Dir: r.checkout, Model: "opus", Name: "Saltpaw",
		Session: "saltpaw", Prompt: "go", Skill: launcher.Skill{Kind: "none"}, Issues: []string{handIssue}, Resources: []string{"phone"}})
	if lerr != nil {
		t.Fatalf("LaunchOrder = %v", lerr)
	}
	r.started(t, 1)
	mux := http.NewServeMux()
	r.s.Routes(mux)
	return &handRig{&nextRig{wakeRig: r, mux: mux}}
}

func (r *handRig) hand(session, body string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/api/ships/"+session+"/commodore", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	r.mux.ServeHTTP(rec, req)
	return rec
}

// fullPane is everything the pane has shown, wrapped lines joined, so a long path in the prompt reads whole.
func (r *handRig) fullPane(t *testing.T) string {
	t.Helper()
	out, err := exec.Command(r.s.Launcher.Tmux, "-S", r.s.Launcher.Socket, "capture-pane", "-p", "-J", "-S", "-", "-t", "saltpaw").CombinedOutput()
	if err != nil {
		t.Fatalf("capture-pane: %v: %s", err, out)
	}
	return string(out)
}

var refPathInPrompt = regexp.MustCompile(`\S*/ships/saltpaw/[\w.\-]+`)

// refPath is the file the typed prompt names, trimmed of the punctuation a sentence puts after it.
func (r *handRig) refPath(t *testing.T) string {
	t.Helper()
	m := refPathInPrompt.FindString(r.fullPane(t))
	if m == "" {
		t.Fatalf("the prompt names no ref file under ships/saltpaw/; pane:\n%s", r.fullPane(t))
	}
	return strings.TrimRight(m, ".,;:)\"'`")
}

// endTurn is what the ship's Stop hook does, then one pass of the poller.
func (r *handRig) endTurn(t *testing.T) {
	t.Helper()
	r.turn(t, "needs_you", "stop")
	r.s.advanceHands()
	r.s.settleWG.Wait()
}

// queue hands the working ship and walks it to the prompt being typed, answering the file the prompt names.
func (r *handRig) queue(t *testing.T, body string) string {
	t.Helper()
	r.turn(t, "working", "")
	if rec := r.hand("saltpaw", body); rec.Code != http.StatusAccepted || strings.TrimSpace(rec.Body.String()) != `{"handing":true}` {
		t.Fatalf("hand = %d %s, want 202 {\"handing\":true}", rec.Code, rec.Body)
	}
	r.s.advanceHands()
	r.s.settleWG.Wait()
	if strings.Contains(r.fullPane(t), "/ships/saltpaw/") {
		t.Fatal("the prompt reached a ship mid-turn")
	}
	r.endTurn(t)
	waitUntil(t, "the prompt at the ship's prompt", func() bool { return strings.Contains(r.fullPane(t), "/ships/saltpaw/") })
	return r.refPath(t)
}

func writeRef(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func (r *handRig) setPaneOption(t *testing.T, name, value string) {
	t.Helper()
	if out, err := exec.Command(r.s.Launcher.Tmux, "-S", r.s.Launcher.Socket, "set-option", "-p", "-t", "saltpaw", name, value).CombinedOutput(); err != nil {
		t.Fatalf("set-option %s: %v: %s", name, err, out)
	}
	_ = r.s.Host.Sync(context.Background())
}

// onCopilot makes saltpaw a Copilot ship in a fleet with Commodore installed for Copilot, and answers the events file its launch recorded.
func (r *wakeRig) onCopilot(t *testing.T) (id, events string) {
	t.Helper()
	argv, _ := r.started(t, 1)
	id = sessionIDOf(t, argv)
	home := claudeEnv(t)["CLAUDE_CONFIG_DIR"] // a skills/commodore there is where Copilot looks too
	fleet := &r.s.Launcher.Config().Fleets[0]
	fleet.Harnesses = append(fleet.Harnesses, config.Harness{Name: "copilot", Executable: fleet.Harnesses[0].Executable, Found: true,
		Env: map[string]string{"COPILOT_HOME": home}})
	events = filepath.Join(home, "session-state", id, "events.jsonl")
	for name, value := range map[string]string{"@admiral-harness": "copilot", "@admiral-transcript": "1 launch " + events} {
		if out, err := exec.Command(r.s.Launcher.Tmux, "-S", r.s.Launcher.Socket, "set-option", "-p", "-t", "saltpaw", name, value).CombinedOutput(); err != nil {
			t.Fatalf("set-option %s: %v: %s", name, err, out)
		}
	}
	return id, events
}

func TestHandToCommodoreRelaunchesACopilotShipResumingItsConversation(t *testing.T) {
	t.Parallel()
	r := newHandRig(t)
	id, _ := r.onCopilot(t)
	r.drawCopilotBox(t)
	writeRef(t, r.queue(t, `{"kind":"issue"}`), "https://github.com/Acme/Widgets/issues/9\n")
	r.endTurn(t)

	argv, _ := r.started(t, 3) // the second start is the --version probe
	if i := slices.Index(argv, "--resume"); i < 0 || i+1 >= len(argv) || argv[i+1] != id {
		t.Errorf("relaunch argv = %q, want --resume %s", argv, id)
	}
	if want := "--interactive=/commodore https://github.com/Acme/Widgets/issues/9"; !slices.Contains(argv, want) {
		t.Errorf("relaunch argv = %q, want %q", argv, want)
	}
	waitUntil(t, "the ship relaunched as Commodore", func() bool { return r.options(t, "saltpaw")["skill-kind"] == "commodore" })
	if o := r.options(t, "saltpaw"); o["harness"] != "copilot" {
		t.Errorf("relaunched options = %v, want a Copilot ship", o)
	}
}

// drawCopilotBox swaps saltpaw's program for one that shows Copilot's message box, which a prompt is only typed into.
func (r *handRig) drawCopilotBox(t *testing.T) {
	t.Helper()
	// Renamed into place, so the program never reads half a command.
	box := filepath.Join(r.rec, "box")
	if err := os.WriteFile(box+".tmp", []byte(copilotBoxCommand("/dev/null")), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(box+".tmp", box); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "Copilot's message box", func() bool { return strings.Contains(r.fullPane(t), "❯") })
}

// wantRefusedBeforeAnySideEffect asserts the status, a JSON error and that nothing was queued, typed or logged.
func (r *handRig) wantRefusedBeforeAnySideEffect(t *testing.T, rec *httptest.ResponseRecorder, status int) string {
	t.Helper()
	msg := wantError(t, rec, status, "hand")
	r.s.advanceHands()
	r.s.settleWG.Wait()
	if strings.Contains(r.fullPane(t), "/ships/saltpaw/") {
		t.Error("a refused hand still typed its prompt")
	}
	if got := outcomeLines(t, r.home, "saltpaw", "handing"); len(got) != 0 {
		t.Errorf("handing records = %v, want none for a refused hand", got)
	}
	return msg
}

func TestHandToCommodoreRefusesWhatCannotBeHanded(t *testing.T) {
	t.Parallel()
	messages := map[string]string{}
	note := func(t *testing.T, name, msg string) {
		t.Helper()
		for other, m := range messages {
			if m == msg {
				t.Errorf("%s and %s refuse with the same message %q: each reason has its own", name, other, msg)
			}
		}
		messages[name] = msg
	}

	t.Run("an unknown ship is 404, and a bad body is 400", func(t *testing.T) {
		r := newHandRig(t)
		r.turn(t, "needs_you", "stop")
		wantError(t, r.hand("nosuchship", `{"kind":"issue"}`), http.StatusNotFound, "an unknown ship")
		for _, body := range map[string]string{
			"no body":               ``,
			"no kind":               `{}`,
			"an unknown kind":       `{"kind":"banana"}`,
			"other without text":    `{"kind":"other"}`,
			"other with blank text": `{"kind":"other","text":"  \n "}`,
			"a control character":   `{"kind":"other","text":"a\u0007b"}`,
			"text over 4 KiB":       `{"kind":"other","text":"` + strings.Repeat("x", 4097) + `"}`,
		} {
			r.wantRefusedBeforeAnySideEffect(t, r.hand("saltpaw", body), http.StatusBadRequest)
		}
	})

	t.Run("a ship that is returning to port", func(t *testing.T) {
		r := newHandRig(t)
		r.turn(t, "needs_you", "stop")
		if rec := r.returnToPort("saltpaw"); rec.Code != http.StatusOK {
			t.Fatalf("return = %d %s", rec.Code, rec.Body)
		}
		note(t, "returning", r.wantRefusedBeforeAnySideEffect(t, r.hand("saltpaw", `{"kind":"issue"}`), http.StatusConflict))
	})

	t.Run("a ship already being handed", func(t *testing.T) {
		r := newHandRig(t)
		r.turn(t, "working", "")
		if rec := r.hand("saltpaw", `{"kind":"issue"}`); rec.Code != http.StatusAccepted {
			t.Fatalf("first hand = %d %s, want 202", rec.Code, rec.Body)
		}
		note(t, "handing", wantError(t, r.hand("saltpaw", `{"kind":"issue"}`), http.StatusConflict, "a second hand"))
		if got := outcomeLines(t, r.home, "saltpaw", "handing"); len(got) != 1 {
			t.Errorf("handing records = %v, want one", got)
		}
	})

	t.Run("a ship that exited", func(t *testing.T) {
		r := newHandRig(t)
		if err := os.WriteFile(filepath.Join(r.rec, "exit"), []byte("0"), 0o600); err != nil {
			t.Fatal(err)
		}
		waitUntil(t, "the pane to die", func() bool {
			_ = r.s.Host.Sync(context.Background())
			for _, sess := range r.s.sessions() {
				if sess.Name == "saltpaw" && sess.PaneDead {
					return true
				}
			}
			return false
		})
		note(t, "exited", wantError(t, r.hand("saltpaw", `{"kind":"issue"}`), http.StatusConflict, "an exited ship"))
	})

	t.Run("a moored ship", func(t *testing.T) {
		w := newWakeRig(t, 0)
		w.moored(t, 1)
		mux := http.NewServeMux()
		w.s.Routes(mux)
		r := &handRig{&nextRig{wakeRig: w, mux: mux}}
		note(t, "moored", wantError(t, r.hand("saltpaw", `{"kind":"issue"}`), http.StatusConflict, "a moored ship"))
	})

	t.Run("a ship whose conversation id is not the one it was started with", func(t *testing.T) {
		r := newHandRig(t)
		r.turn(t, "needs_you", "stop")
		forged := filepath.Join(r.home, "claude", "projects", "zz", "11111111-2222-4333-8444-555555555555.jsonl")
		r.setPaneOption(t, "@admiral-transcript", "1 launch "+forged)
		note(t, "unbound", r.wantRefusedBeforeAnySideEffect(t, r.hand("saltpaw", `{"kind":"issue"}`), http.StatusConflict))
	})

	t.Run("a ship that is already Commodore", func(t *testing.T) {
		r := newHandRig(t)
		r.turn(t, "needs_you", "stop")
		r.setPaneOption(t, "@admiral-skill-kind", "commodore")
		note(t, "commodore", r.wantRefusedBeforeAnySideEffect(t, r.hand("saltpaw", `{"kind":"issue"}`), http.StatusConflict))
	})

	t.Run("a restricted ship", func(t *testing.T) {
		r := newHandRig(t)
		r.turn(t, "needs_you", "stop")
		r.s.EventShip = func(fleet, session string) (bool, bool, string, error) { return session == "saltpaw", false, "", nil }
		note(t, "restricted", r.wantRefusedBeforeAnySideEffect(t, r.hand("saltpaw", `{"kind":"issue"}`), http.StatusConflict))
	})

	t.Run("a ship an outside event launched", func(t *testing.T) {
		r := newHandRig(t)
		r.turn(t, "needs_you", "stop")
		r.s.EventShip = func(fleet, session string) (bool, bool, string, error) { return false, session == "saltpaw", "T0", nil }
		note(t, "event", r.wantRefusedBeforeAnySideEffect(t, r.hand("saltpaw", `{"kind":"issue"}`), http.StatusConflict))
	})
}

func TestHandToCommodoreWaitsForTheTurnThenAsksForAnIssueInTheShipsRepo(t *testing.T) {
	t.Parallel()
	r := newHandRig(t)
	ref := r.queue(t, `{"kind":"issue"}`)

	if !strings.HasPrefix(ref, r.home+"/ships/saltpaw/") {
		t.Errorf("ref file %q is not under $ADMIRAL_HOME/ships/saltpaw/", ref)
	}
	if strings.HasPrefix(ref, r.checkout) {
		t.Errorf("ref file %q is inside the checkout", ref)
	}
	pane := r.fullPane(t)
	if !strings.Contains(pane, handIssue) {
		t.Errorf("the prompt does not name the issue the ship was launched from (%s); pane:\n%s", handIssue, pane)
	}
	if got := outcomeLines(t, r.home, "saltpaw", "handing"); len(got) != 1 {
		t.Errorf("handing records = %v, want one", got)
	}
	if !r.afloat() {
		t.Error("the ship was stopped before its ref file was read")
	}
}

func TestHandToCommodoreOtherQuotesTheEngineersTextInThePrompt(t *testing.T) {
	t.Parallel()
	r := newHandRig(t)
	r.queue(t, `{"kind":"other","text":"write the design to a doc\nand keep it short"}`)
	pane := r.fullPane(t)
	for _, want := range []string{"write the design to a doc", "and keep it short"} {
		if !strings.Contains(pane, want) {
			t.Errorf("the prompt lacks the engineer's text %q; pane:\n%s", want, pane)
		}
	}
}

func TestHandToCommodoreStopsTheShipAndRelaunchesItAsCommodoreOnAGoodIssueRef(t *testing.T) {
	t.Parallel()
	r := newHandRig(t)
	ref := r.queue(t, `{"kind":"issue"}`)
	writeRef(t, ref, "https://github.com/Acme/Widgets/issues/9\n")
	r.endTurn(t)

	r.started(t, 2)
	waitUntil(t, "the ship relaunched as Commodore", func() bool { return r.options(t, "saltpaw")["skill-kind"] == "commodore" })
	o := r.options(t, "saltpaw")
	if o["name"] != "Saltpaw" || o["dir"] != r.checkout || o["fleet"] != "work" || o["harness"] != "claude" || o["url"] != handIssue {
		t.Errorf("relaunched options = %v, want the same name, fleet, harness, dir and issue", o)
	}
	if got := outcomeLines(t, r.home, "saltpaw", "stopped"); len(got) != 1 || got[0]["handed"] != true {
		t.Errorf("stopped records = %v, want one marked handed", got)
	}
	if got := outcomeLines(t, r.home, "saltpaw", "handed"); len(got) != 1 || got[0]["ref"] != "https://github.com/Acme/Widgets/issues/9" {
		t.Errorf("handed records = %v, want one naming the ref", got)
	}
	if _, err := os.Stat(ref); err == nil {
		t.Error("the ref file is still there after it was read")
	}
}

func TestHandToCommodoreAcceptsAnOtherBriefUnderTheShipsRefDirectory(t *testing.T) {
	t.Parallel()
	r := newHandRig(t)
	r.queue(t, `{"kind":"other","text":"brief it"}`)
	brief := filepath.Join(r.home, "ships", "saltpaw", "brief.md")
	writeRef(t, brief, "the design\n")
	writeRef(t, r.refPath(t), brief+"\n")
	r.endTurn(t)

	r.started(t, 2)
	waitUntil(t, "the ship relaunched as Commodore", func() bool { return r.options(t, "saltpaw")["skill-kind"] == "commodore" })
	// the ref given to Commodore is the resolved path
	want, err := filepath.EvalSymlinks(brief)
	if err != nil {
		t.Fatal(err)
	}
	if got := outcomeLines(t, r.home, "saltpaw", "handed"); len(got) != 1 || got[0]["ref"] != want {
		t.Errorf("handed records = %v, want one naming %s", got, want)
	}
}

func TestHandToCommodoreLeavesTheShipRunningOnABadRef(t *testing.T) {
	t.Parallel()
	outside := filepath.Join(t.TempDir(), "elsewhere.md")
	for _, c := range []struct {
		name  string
		write func(t *testing.T, r *handRig, ref string)
	}{
		{"an issue in another repo", func(t *testing.T, r *handRig, ref string) {
			writeRef(t, ref, "https://github.com/other/widgets/issues/9\n")
		}},
		{"a file outside both roots", func(t *testing.T, r *handRig, ref string) {
			writeRef(t, outside, "the design\n")
			writeRef(t, ref, outside+"\n")
		}},
		{"a symlink in the checkout that escapes it", func(t *testing.T, r *handRig, ref string) {
			writeRef(t, outside, "the design\n")
			link := filepath.Join(r.checkout, "design.md")
			if err := os.Symlink(outside, link); err != nil {
				t.Fatal(err)
			}
			writeRef(t, ref, link+"\n")
		}},
		{"an empty file under the checkout", func(t *testing.T, r *handRig, ref string) {
			empty := filepath.Join(r.checkout, "empty.md")
			writeRef(t, empty, "")
			writeRef(t, ref, empty+"\n")
		}},
		{"an empty ref file", func(t *testing.T, r *handRig, ref string) { writeRef(t, ref, "") }},
		{"no ref file", func(t *testing.T, r *handRig, ref string) {}},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newHandRig(t)
			ref := r.queue(t, `{"kind":"issue"}`)
			c.write(t, r, ref)
			r.endTurn(t)

			if !r.afloat() {
				t.Fatal("the ship was stopped on a bad ref")
			}
			if _, err := os.Stat(filepath.Join(r.rec, "argv-2")); err == nil {
				t.Error("the ship was relaunched on a bad ref")
			}
			got := outcomeLines(t, r.home, "saltpaw", "handing_failed")
			if len(got) != 1 || got[0]["reason"] == nil || got[0]["reason"] == "" {
				t.Errorf("handing_failed records = %v, want one with a reason", got)
			}
			if got := outcomeLines(t, r.home, "saltpaw", "stopped"); len(got) != 0 {
				t.Errorf("stopped records = %v, want none", got)
			}
			if _, err := os.Stat(ref); err == nil {
				t.Error("the ref file is still there after it was read")
			}
			if n := strings.Count(r.fullPane(t), "/ships/saltpaw/"); n != 1 {
				t.Errorf("the prompt was typed %d times, want once: Admiral never retries on its own", n)
			}
			if rec := r.hand("saltpaw", `{"kind":"issue"}`); rec.Code != http.StatusAccepted {
				t.Errorf("a second hand after the bad ref = %d %s, want 202: the mark is cleared", rec.Code, rec.Body)
			}
		})
	}
}

func TestHandToCommodoreRecordsWhyAndLeavesTheShipStoppedWhenTheRelaunchFails(t *testing.T) {
	t.Parallel()
	r := newHandRig(t)
	ref := r.queue(t, `{"kind":"issue"}`)
	sessionID := sessionIDOf(t, mustArgv(t, r, 1))
	writeRef(t, ref, "https://github.com/acme/widgets/issues/9\n")
	r.mu.Lock()
	r.refuseName, r.refuseWhy = "phone", "busy"
	r.mu.Unlock()
	r.endTurn(t)

	waitUntil(t, "the ship to be stopped", func() bool { return !r.afloat() })
	got := outcomeLines(t, r.home, "saltpaw", "handing_failed")
	if len(outcomeLines(t, r.home, "saltpaw", "usage")) == 0 {
		t.Error("the stopped ship has no usage record")
	}
	if len(got) != 1 || !strings.Contains(fmt.Sprint(got[0]["reason"]), "phone") || got[0]["conversation"] != sessionID {
		t.Errorf("handing_failed records = %v, want the reason and conversation %s", got, sessionID)
	}
	if _, err := os.Stat(filepath.Join(r.rec, "argv-2")); err == nil {
		t.Error("the relaunch went ahead")
	}
}

func mustArgv(t *testing.T, r *handRig, n int) []string {
	t.Helper()
	argv, _ := r.started(t, n)
	return argv
}

func TestHandToCommodoreFailsWhenAPaneOptionChangesDuringThePromptedTurn(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ option, value, field string }{
		{"@admiral-fleet", "personal", "fleet"},
		{"@admiral-dir", "/tmp", "dir"},
	} {
		t.Run(c.field, func(t *testing.T) {
			r := newHandRig(t)
			ref := r.queue(t, `{"kind":"issue"}`)
			r.setPaneOption(t, c.option, c.value)
			writeRef(t, ref, handIssue+"\n")
			r.endTurn(t)

			got := outcomeLines(t, r.home, "saltpaw", "handing_failed")
			if len(got) != 1 || !strings.Contains(fmt.Sprint(got[0]["reason"]), c.field) {
				t.Errorf("handing_failed records = %v, want one naming %q", got, c.field)
			}
			if !r.afloat() {
				t.Error("the ship was stopped though a pane option changed")
			}
			if _, err := os.Stat(filepath.Join(r.rec, "argv-2")); err == nil {
				t.Error("the ship was relaunched though a pane option changed")
			}
		})
	}
}

func TestAHandingMarkAdmiralHoldsNoEntryForIsClearedAndFails(t *testing.T) {
	t.Parallel()
	r := newHandRig(t)
	r.turn(t, "working", "")
	r.setPaneOption(t, "@admiral-handing", "sent")
	r.s.advanceHands()
	r.s.settleWG.Wait()

	got := outcomeLines(t, r.home, "saltpaw", "handing_failed")
	if len(got) != 1 || !strings.Contains(fmt.Sprint(got[0]["reason"]), "lost track") {
		t.Errorf("handing_failed records = %v, want one saying Admiral lost track", got)
	}
	if mark := r.options(t, "saltpaw")["handing"]; mark != "" {
		t.Errorf("handing mark = %q, want it cleared", mark)
	}
	if !r.afloat() {
		t.Error("the ship was stopped for a mark nothing held")
	}
}

func TestStoppingAShipDuringAHandFailsTheHandAndLeavesNoHandedRecord(t *testing.T) {
	t.Parallel()
	r := newHandRig(t)
	r.turn(t, "working", "")
	if rec := r.hand("saltpaw", `{"kind":"issue"}`); rec.Code != http.StatusAccepted {
		t.Fatalf("hand = %d %s", rec.Code, rec.Body)
	}
	r.stopShip(t, "saltpaw")

	if got := outcomeLines(t, r.home, "saltpaw", "handing_failed"); len(got) != 1 {
		t.Errorf("handing_failed records = %v, want one", got)
	}
	r.s.advanceHands()
	r.s.settleWG.Wait()
	if got := outcomeLines(t, r.home, "saltpaw", "handing_failed"); len(got) != 1 {
		t.Errorf("handing_failed records after another pass = %v, want still one", got)
	}
	if got := outcomeLines(t, r.home, "saltpaw", "handed"); len(got) != 0 {
		t.Errorf("handed records = %v, want none", got)
	}
}

func TestAShipBeingHandedCannotReturnToPort(t *testing.T) {
	t.Parallel()
	r := newHandRig(t)
	r.turn(t, "working", "")
	if rec := r.hand("saltpaw", `{"kind":"issue"}`); rec.Code != http.StatusAccepted {
		t.Fatalf("hand = %d %s", rec.Code, rec.Body)
	}
	if rec := r.returnToPort("saltpaw"); rec.Code != http.StatusConflict {
		t.Errorf("return = %d %s, want 409", rec.Code, rec.Body)
	}
	if sh, _ := r.s.find("saltpaw"); sh.Options["returning"] != "" {
		t.Error("the refused return still marked the ship")
	}
}

func TestAShipBeingHandedIsNotMooredAtTheEndOfItsTurnForADoneReportWithAnOpenPR(t *testing.T) {
	t.Parallel()
	h := newHandRig(t)
	r := &liveRig{nextRig: h.nextRig, gh: &openGH{open: map[string]bool{livePR7: true}}, stamp: time.Now()}
	r.s.GitHub = func(string) moor.GitHub { return r.gh }
	r.s.baselineAll()
	tmuxtest.Go(t, r.s.Run)
	r.turn(t, "working", "")
	r.writeReport(t, "done", livePR7)
	waitUntil(t, "GitHub to confirm the PR", func() bool { s, _, _ := r.wire(t); return len(s.OpenPRs) == 1 })
	if rec := h.hand("saltpaw", `{"kind":"issue"}`); rec.Code != http.StatusAccepted {
		t.Fatalf("hand = %d %s", rec.Code, rec.Body)
	}
	r.turn(t, "needs_you", "stop")
	holdsFor(t, settleHold(), "the ship moored while it was being handed", func() bool {
		s, _, _ := r.wire(t)
		_, err := os.Stat(r.mooredFile())
		return s.Status != "moored" && err != nil && r.live(t)
	})
}

func TestAHandOnAShipThatExitsFirstLeavesNoFailureLineOnTheEndedShip(t *testing.T) {
	t.Parallel()
	r := newHandRig(t)
	r.queue(t, `{"kind":"issue"}`)
	if err := os.WriteFile(filepath.Join(r.rec, "exit"), []byte("0"), 0o600); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "the handing_failed record", func() bool {
		_ = r.s.Host.Sync(context.Background())
		r.s.advanceHands()
		r.s.settleWG.Wait()
		return len(outcomeLines(t, r.home, "saltpaw", "handing_failed")) > 0
	})
	if v, ok := r.saltpaw(t)["hand_failed"]; ok {
		t.Errorf("an ended ship carries hand_failed = %v", v)
	}
}
