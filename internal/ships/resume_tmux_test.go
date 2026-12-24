// Resuming a lost ship: what the list offers, what comes back and what is refused.
package ships

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/actor"
	"github.com/jbuffin/admiral/internal/config"
	"github.com/jbuffin/admiral/internal/launcher"
	"github.com/jbuffin/admiral/internal/moor"
	"github.com/jbuffin/admiral/internal/server"
	"github.com/jbuffin/admiral/internal/sessionhost"
	"github.com/jbuffin/admiral/internal/testexe"
)

const lostNote = "Admiral lost this session at 2026-01-02 15:04 (the Mac restarted or tmux stopped) and resumed it in the same conversation. Background tasks, Monitors and crew boats from before are gone."

var lostAtNoon = time.Date(2026, 1, 2, 15, 4, 0, 0, time.Local)

func (r *wakeRig) claudeDir() string {
	return config.IdentityDir("claude", r.s.Launcher.Config().Fleets[0].Harnesses[0].Env)
}

func (r *wakeRig) transcriptOf(t *testing.T, sh Ship) string {
	t.Helper()
	rec, ok := r.launchRecord(t, sh.Name)
	if !ok || rec.Conversation == "" {
		t.Fatalf("%s has no launch record with a conversation: %+v", sh.Session, rec)
	}
	// Claude Code names the project folder after the directory with its symlinks resolved.
	return launcher.ConversationPath("claude", r.claudeDir(), resolved(rec.Dir), rec.Conversation)
}

func (r *wakeRig) writeTranscript(t *testing.T, sh Ship) {
	t.Helper()
	p := r.transcriptOf(t, sh)
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

// loses kills the ship's session and lets the service find it lost.
func (r *wakeRig) loses(t *testing.T, pass func(), sh Ship) {
	t.Helper()
	r.started(t, 1) // a harness killed before it records its start would leave the Resume to take slot 1
	r.kill(t, sh.Session)
	pass()
	pass()
	r.wantLost(t, sh)
}

func (r *wakeRig) amendRecordFile(t *testing.T, name string, change func(*moor.LaunchRecord)) {
	t.Helper()
	r.s.recordsMu.Lock() // a pass between this read and write would put the old record back
	defer r.s.recordsMu.Unlock()
	rec, ok := r.launchRecord(t, name)
	if !ok {
		t.Fatalf("%s has no launch record", name)
	}
	change(&rec)
	if err := moor.WriteLaunch(r.home, rec); err != nil {
		t.Fatal(err)
	}
}

// offered is the ship's `recover` field as the list on the wire has it.
func (r *wakeRig) offered(t *testing.T, session string) string {
	t.Helper()
	mux := http.NewServeMux()
	r.s.Routes(mux)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest("GET", "/api/ships", nil))
	var body struct {
		Ships []map[string]any `json:"ships"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("GET /api/ships: %v: %s", err, rec.Body)
	}
	for _, s := range body.Ships {
		if s["session"] == session {
			v, _ := s["recover"].(string)
			return v
		}
	}
	t.Fatalf("%s is not listed", session)
	return ""
}

func (r *wakeRig) mustResume(t *testing.T, session string) {
	t.Helper()
	if rec := r.post(t, "/api/ships/"+session+"/resume"); rec.Code != http.StatusCreated {
		t.Fatalf("POST resume = %d %s, want 201 as wake answers: a lost ship cannot be resumed", rec.Code, rec.Body)
	}
}

// resumed is every argument of the harness's second start, which must resume the ship's conversation.
func (r *wakeRig) resumed(t *testing.T, sh Ship) []string {
	t.Helper()
	argv, _ := r.started(t, 2)
	rec, _ := r.launchRecord(t, sh.Name)
	if i := slices.Index(argv, "--resume"); i < 0 || i+1 >= len(argv) || argv[i+1] != rec.Conversation {
		t.Errorf("argv = %q, want --resume %s", argv, rec.Conversation)
	}
	return argv
}

func (r *wakeRig) eventsOf(t *testing.T, session, event string) []map[string]any {
	t.Helper()
	r.s.Outcomes.Flush()
	return outcomeLines(t, r.home, session, event)
}

func TestALostShipSaysWhatResumeItOffers(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		want string
		set  func(t *testing.T, r *wakeRig, sh Ship)
	}{
		{"its transcript is there", "resume", func(t *testing.T, r *wakeRig, sh Ship) { r.writeTranscript(t, sh) }},
		{"no transcript", "fresh", nil},
		{"the launch chose its own session", "fresh", func(t *testing.T, r *wakeRig, sh Ship) {
			r.writeTranscript(t, sh)
			r.amendRecordFile(t, sh.Name, func(rec *moor.LaunchRecord) { rec.OwnSession = true })
		}},
		{"a live ship holds the conversation", "fresh", func(t *testing.T, r *wakeRig, sh Ship) {
			r.writeTranscript(t, sh)
			rec, _ := r.launchRecord(t, sh.Name)
			r.mustLaunch(t, func(q *launcher.Request) { q.ResumeConversation = rec.Conversation })
		}},
		{"a restricted ship", "", func(t *testing.T, r *wakeRig, sh Ship) {
			r.writeTranscript(t, sh)
			r.amendRecordFile(t, sh.Name, func(rec *moor.LaunchRecord) { rec.Restricted = true })
		}},
		{"an event ship", "", func(t *testing.T, r *wakeRig, sh Ship) {
			r.writeTranscript(t, sh)
			r.amendRecordFile(t, sh.Name, func(rec *moor.LaunchRecord) { rec.Event = true })
		}},
		{"a promoted ship", "", func(t *testing.T, r *wakeRig, sh Ship) {
			r.writeTranscript(t, sh)
			r.amendRecordFile(t, sh.Name, func(rec *moor.LaunchRecord) { rec.Promoted = true })
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			r := newWakeRig(t, 0)
			pass, _ := r.running(t)
			sh := r.mustLaunch(t, nil)
			if got := r.offered(t, sh.Session); got != "" {
				t.Errorf("a running ship offers %q, want nothing", got)
			}
			r.loses(t, pass, sh)
			if tc.set != nil {
				tc.set(t, r, sh)
			}
			if got := r.offered(t, sh.Session); got != tc.want {
				t.Errorf("recover = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestResumingAShipThatWasUnderwayTellsItWhatItLost(t *testing.T) {
	t.Parallel()
	r := newWakeRig(t, 0)
	pass, _ := r.running(t)
	sh := r.mustLaunch(t, nil)
	r.writeTranscript(t, sh)
	r.loses(t, pass, sh)
	r.amendRecordFile(t, sh.Name, func(rec *moor.LaunchRecord) {
		rec.LostAt = lostAtNoon
		rec.CrewBoats = []moor.Boat{{Name: "tern", Role: "scribe"}, {Name: "gull"}}
	})

	r.mustResume(t, sh.Session)

	argv := r.resumed(t, sh)
	want := lostNote + " Your crew boats were: tern (scribe), gull."
	if got := argv[len(argv)-1]; got != want {
		t.Errorf("prompt = %q, want %q", got, want)
	}
	got, ok := r.listed(sh.Session)
	if !ok || got.Status != StatusUnderway || got.Name != sh.Name {
		t.Errorf("after Resume the ship is %+v (listed %v), want %s underway", got, ok, sh.Name)
	}
	if o := r.offered(t, sh.Session); o != "" {
		t.Errorf("a resumed ship still offers %q", o)
	}
	if rec, ok := r.launchRecord(t, sh.Name); !ok || !rec.LostAt.IsZero() {
		t.Errorf("record after Resume = %+v (%v), want it kept with the lost mark cleared", rec, ok)
	}
	if woken := r.eventsOf(t, sh.Session, "woken"); len(woken) != 1 || woken[0]["by"] != "lost" {
		t.Errorf("woken outcomes = %v, want one by lost", woken)
	}
	if launched := r.eventsOf(t, sh.Session, "launched"); len(launched) != 1 {
		t.Errorf("launched outcomes = %v, want only the first launch's", launched)
	}
}

func TestResumingAShipThatWasWaitingGivesItNoPrompt(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, reason, status, wantReason string }{
		{"standing by", "stop", StatusStandingBy, ""},
		{"needed you", "question", StatusNeedsYou, "idle"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			r := newWakeRig(t, 0)
			pass, _ := r.running(t)
			sh := r.mustLaunch(t, nil)
			launch, _ := r.started(t, 1)
			first := launch[len(launch)-1]
			if !strings.HasPrefix(first, "go") {
				t.Fatalf("the first launch's last argument = %q, want its prompt", first)
			}
			r.writeTranscript(t, sh)
			r.tmux(t, "set-option", "-p", "-t", "="+sh.Session+":", "@admiral-reason", tc.reason)
			r.tmux(t, "set-option", "-p", "-t", "="+sh.Session+":", "@admiral-state", "needs_you")
			pass()
			r.loses(t, pass, sh)

			r.mustResume(t, sh.Session)

			argv := r.resumed(t, sh)
			for _, a := range argv {
				if a == first || strings.Contains(a, "Admiral lost") {
					t.Errorf("argv = %q, want no prompt at all", argv)
				}
			}
			got, _ := r.listed(sh.Session)
			if got.Status != tc.status || (tc.wantReason != "" && got.Reason != tc.wantReason) {
				t.Errorf("status = %q reason %q, want %q %q", got.Status, got.Reason, tc.status, tc.wantReason)
			}
		})
	}
}

func TestAResumedCommodoreIsToldWhateverItWasDoing(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, reason, suffix string
		boats                []moor.Boat
	}{
		{"needed you, no crew boats", "question", "", nil},
		{"standing by, with crew boats", "stop", " Your crew boats were: tern (scribe).", []moor.Boat{{Name: "tern", Role: "scribe"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			r := newWakeRig(t, 0)
			pass, _ := r.running(t)
			writeRef(t, filepath.Join(r.claudeDir(), "skills", "commodore", "SKILL.md"), "---\nname: commodore\ndescription: plan a campaign\n---\n")
			sh := r.mustLaunch(t, func(q *launcher.Request) { q.Skill = launcher.Skill{Kind: "commodore"} })
			r.writeTranscript(t, sh)
			r.tmux(t, "set-option", "-p", "-t", "="+sh.Session+":", "@admiral-reason", tc.reason)
			r.tmux(t, "set-option", "-p", "-t", "="+sh.Session+":", "@admiral-state", "needs_you")
			pass()
			r.loses(t, pass, sh)
			r.amendRecordFile(t, sh.Name, func(rec *moor.LaunchRecord) { rec.LostAt, rec.CrewBoats = lostAtNoon, tc.boats })

			r.mustResume(t, sh.Session)

			argv := r.resumed(t, sh)
			if got := argv[len(argv)-1]; got != lostNote+tc.suffix {
				t.Errorf("prompt = %q, want %q", got, lostNote+tc.suffix)
			}
		})
	}
}

func TestAResumeDoesNotCountAgainstMaxShips(t *testing.T) {
	t.Parallel()
	r := newWakeRig(t, 1)
	pass, _ := r.running(t)
	auto := func(q *launcher.Request) { q.Autopilot = true }
	sh := r.mustLaunch(t, auto)
	r.writeTranscript(t, sh)
	r.loses(t, pass, sh)
	r.mustLaunch(t, auto) // fills the cap

	r.mustResume(t, sh.Session)

	if _, lerr := r.s.Launch(t.Context(), r.keyReq(auto)); lerr == nil || lerr.Cause != launcher.CauseCap {
		t.Errorf("another autopilot launch = %v, want it held by max_ships", lerr)
	}
}

// orderIs answers one order until gone, then none.
type orderIs struct {
	stubOrder
	gone *bool
}

func (o orderIs) Order(source, id string) (string, string, string, string, string, *launcher.Error) {
	if *o.gone {
		return "", "", "", "", "", &launcher.Error{Status: http.StatusNotFound, Msg: "no such order"}
	}
	return "ORDER-TEXT-MARKER", "Fix it", "", "https://github.com/acme/widgets/issues/3", "p", nil
}

func TestAResumeOfARoundZeroOrderShipPassesItsOwnHolds(t *testing.T) {
	t.Parallel()
	r := newWakeRig(t, 0)
	gone := false
	r.s.Orders = orderIs{gone: &gone}
	pass, _ := r.running(t)
	order := func(q *launcher.Request) {
		q.Source, q.OrderID, q.Prompt, q.Resources = "s", "o1", "", []string{"phone"}
	}
	sh := r.mustLaunch(t, order)
	r.writeTranscript(t, sh)
	r.loses(t, pass, sh)
	gone = true // the order is not read again

	r.mustResume(t, sh.Session)

	got, _ := r.listed(sh.Session)
	if got.Title != sh.Title || got.URL != sh.URL || got.URL == "" {
		t.Errorf("resumed ship has title %q url %q, want %q %q", got.Title, got.URL, sh.Title, sh.URL)
	}
	gone = false
	if _, lerr := r.s.Launch(t.Context(), r.keyReq(order)); lerr == nil {
		t.Error("a second launch of the resumed ship's order was accepted, want it held")
	}
}

func TestAResumeOfAShipWithNoOrderKeepsItsTitleAndLink(t *testing.T) {
	t.Parallel()
	r := newWakeRig(t, 0)
	pass, _ := r.running(t)
	sh := r.mustLaunch(t, nil)
	r.writeTranscript(t, sh)
	r.loses(t, pass, sh)
	const url = "https://github.com/acme/widgets/issues/9"
	r.amendRecordFile(t, sh.Name, func(rec *moor.LaunchRecord) {
		rec.Title, rec.URL, rec.LaunchPRs = "Titled later", url, []string{wakePR}
	})

	r.mustResume(t, sh.Session)

	got, _ := r.listed(sh.Session)
	rec, _ := r.launchRecord(t, sh.Name)
	if got.Title != "Titled later" || got.URL != url || !slices.Equal(rec.LaunchPRs, []string{wakePR}) {
		t.Errorf("resumed ship has title %q url %q launch PRs %v, want the record's", got.Title, got.URL, rec.LaunchPRs)
	}
}

func TestAResumeKeepsTheShipsFirstLaunchStamp(t *testing.T) {
	t.Parallel()
	r := newWakeRig(t, 0)
	pass, _ := r.running(t)
	sh := r.mustLaunch(t, nil)
	r.writeTranscript(t, sh)
	r.loses(t, pass, sh)
	first := time.Date(2026, 1, 1, 8, 0, 0, 0, time.UTC)
	stamp := first.Format(time.RFC3339)
	r.amendRecordFile(t, sh.Name, func(rec *moor.LaunchRecord) { rec.FirstLaunched = stamp })
	if err := r.s.State.SetFirstLaunch(sh.Session, first); err != nil {
		t.Fatal(err)
	}

	r.mustResume(t, sh.Session)

	if at, ok := r.s.State.FirstLaunch(sh.Session); !ok || !at.Equal(first) {
		t.Errorf("first launch in state = %v (%v), want %v", at, ok, first)
	}
	if got, _ := r.listed(sh.Session); got.FirstLaunched != stamp {
		t.Errorf("first_launched = %q, want %q", got.FirstLaunched, stamp)
	}
}

func TestARefusedResumeLeavesTheShipLost(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, offer string
		status      int
		block       func(t *testing.T, r *wakeRig, sh Ship)
	}{
		{"its resource is busy", "resume", http.StatusConflict, func(_ *testing.T, r *wakeRig, _ Ship) {
			r.mu.Lock()
			r.refuseName, r.refuseWhy = "phone", "in use"
			r.mu.Unlock()
		}},
		{"its conversation is gone", "fresh", http.StatusBadRequest, func(t *testing.T, r *wakeRig, sh Ship) {
			if err := os.Remove(r.transcriptOf(t, sh)); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			r := newWakeRig(t, 0)
			pass, _ := r.running(t)
			sh := r.mustLaunch(t, func(q *launcher.Request) { q.Resources = []string{"phone"} })
			r.writeTranscript(t, sh)
			r.loses(t, pass, sh)
			tc.block(t, r, sh)

			rec := r.post(t, "/api/ships/"+sh.Session+"/resume")

			if rec.Code != tc.status {
				t.Fatalf("POST resume = %d %s, want it refused", rec.Code, rec.Body)
			}
			r.wantLost(t, sh)
			if got := r.offered(t, sh.Session); got != tc.offer {
				t.Errorf("recover after the refusal = %q, want %q", got, tc.offer)
			}
			if got, _ := r.listed(sh.Session); got.ResumeFailed || got.FailedExit != nil {
				t.Errorf("listed resume_failed = %v, failed_exit = %v: nothing started, so no harness exited", got.ResumeFailed, got.FailedExit)
			}
			if woken := r.eventsOf(t, sh.Session, "woken"); len(woken) != 0 {
				t.Errorf("woken outcomes = %v, want none", woken)
			}
		})
	}
}

func TestAResumeThatEndsBeforeItsConversationStartsIsLostAgain(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		harness string
		status  int
		killed  bool // by a signal, which leaves no exit code
	}{{harness: "claude"}, {harness: "claude", status: 3}, {harness: "codex", status: 1}, {harness: "claude", killed: true}} {
		status, name := tc.status, tc.harness+" exit "+strconv.Itoa(tc.status)
		if tc.killed {
			name = tc.harness + " killed"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newWakeRig(t, 0)
			codexHome := t.TempDir()
			if err := os.MkdirAll(filepath.Join(r.home, "bin"), 0o700); err != nil {
				t.Fatal(err)
			}
			fleet := &r.s.Launcher.Config().Fleets[0]
			fleet.Harnesses = append(fleet.Harnesses, config.Harness{Name: "codex", Executable: fleet.Harnesses[0].Executable, Found: true,
				Env: map[string]string{"CODEX_HOME": codexHome}})
			// Stands in for `admiral codex-pane`, so the fake harness runs as Codex.
			testexe.Write(t, filepath.Join(r.home, "bin", "admiral"), "#!/bin/sh\nshift 4\nexec \"$@\"\n")
			pass, _ := r.running(t)
			sh := r.mustLaunch(t, func(q *launcher.Request) { q.Harness = tc.harness })
			if tc.harness == "claude" {
				r.writeTranscript(t, sh)
			} else { // a new Codex ship learns its thread from a hook, which this fake never runs
				const thread = "01a1cc45-4c41-7913-b762-947f749d8821"
				rec, _ := r.launchRecord(t, sh.Name)
				r.amendRecordFile(t, sh.Name, func(rec *moor.LaunchRecord) { rec.Conversation = thread })
				writeTranscript(t, filepath.Join(codexHome, "sessions", "2026", "11", "11", "rollout-2026-11-11T15-22-11-"+thread+".jsonl"),
					fmt.Sprintf(`{"type":"session_meta","payload":{"id":%q,"cwd":%q,"timestamp":"2026-11-11T20:20:56.023Z"}}`, thread, resolved(rec.Dir)))
			}
			r.loses(t, pass, sh)
			r.amendRecordFile(t, sh.Name, func(rec *moor.LaunchRecord) { rec.LostAt = lostAtNoon })
			r.mustResume(t, sh.Session)
			r.started(t, 2)

			if tc.killed {
				out, err := exec.Command(r.s.Launcher.Tmux, "-S", r.s.Launcher.Socket, "display-message", "-p", "-t", "="+sh.Session+":", "#{pane_pid}").Output()
				if err != nil {
					t.Fatal(err)
				}
				pid, err := strconv.Atoi(strings.TrimSpace(string(out)))
				if err != nil {
					t.Fatal(err)
				}
				harness, err := os.FindProcess(pid)
				if err != nil {
					t.Fatal(err)
				}
				if err := harness.Kill(); err != nil {
					t.Fatal(err)
				}
			} else if err := os.WriteFile(filepath.Join(r.rec, "exit"), []byte(strconv.Itoa(status)), 0o600); err != nil {
				t.Fatal(err)
			}
			waitUntil(t, "the failed Resume to be listed as lost", func() bool {
				pass()
				got, ok := r.listed(sh.Session)
				return !ok || got.Status == StatusLost || got.Status == StatusAnchored
			})

			got, ok := r.listed(sh.Session)
			if !ok || got.Status != StatusLost {
				t.Fatalf("after the harness exited the ship is %q (listed %v), want lost", got.Status, ok)
			}
			if o := r.offered(t, sh.Session); o != "fresh" {
				t.Errorf("recover = %q, want fresh after a Resume failed", o)
			}
			switch {
			case tc.killed:
				if !got.ResumeFailed || got.FailedExit != nil {
					t.Errorf("listed resume_failed = %v, failed_exit = %v, want true and none", got.ResumeFailed, got.FailedExit)
				}
			case !got.ResumeFailed || got.FailedExit == nil || *got.FailedExit != status:
				t.Errorf("listed resume_failed = %v, failed_exit = %v, want true and %d", got.ResumeFailed, got.FailedExit, status)
			}
			if rec, ok := r.launchRecord(t, sh.Name); !ok || !rec.LostAt.Equal(lostAtNoon) {
				t.Errorf("record = %+v (%v), want it kept with the first lost_at", rec, ok)
			}
			ended := r.eventsOf(t, sh.Session, "ended")
			if len(ended) != 2 || ended[0]["reason"] != "lost" || ended[1]["reason"] != "resume_failed" {
				t.Fatalf("ended outcomes = %v, want lost then resume_failed", ended)
			}
			if code, ok := ended[1]["harness_exit"].(float64); !ok || int(code) != status {
				t.Errorf("harness_exit = %v, want %d", ended[1]["harness_exit"], status)
			}
			for _, k := range []string{"exit_code", "signal", "result"} {
				if v, ok := ended[1][k]; ok {
					t.Errorf("the resume_failed ended carries %s = %v, want no such key", k, v)
				}
			}
		})
	}
}

func TestAShipLostAgainAfterAGoodResumeIsANewLoss(t *testing.T) {
	t.Parallel()
	r := newWakeRig(t, 0)
	pass, _ := r.running(t)
	sh := r.mustLaunch(t, nil)
	r.writeTranscript(t, sh)
	r.loses(t, pass, sh)
	r.amendRecordFile(t, sh.Name, func(rec *moor.LaunchRecord) { rec.LostAt = lostAtNoon })
	r.mustResume(t, sh.Session)
	r.started(t, 2)
	rec, _ := r.launchRecord(t, sh.Name)
	r.tmux(t, "set-option", "-p", "-t", "="+sh.Session+":", sessionhost.ConversationOption,
		strconv.FormatInt(time.Now().UnixNano(), 10)+" resume "+rec.Conversation)
	pass()

	r.kill(t, sh.Session)
	pass()
	pass()

	got, ok := r.listed(sh.Session)
	if !ok || got.Status != StatusLost {
		t.Fatalf("the ship is %q (listed %v), want lost again", got.Status, ok)
	}
	ended := r.eventsOf(t, sh.Session, "ended")
	if len(ended) != 2 || ended[1]["reason"] != "lost" {
		t.Errorf("ended outcomes = %v, want a second lost", ended)
	}
	if o := r.offered(t, sh.Session); o != "resume" {
		t.Errorf("recover = %q, want resume: the last Resume did start", o)
	}
	if rec, _ := r.launchRecord(t, sh.Name); !rec.LostAt.After(lostAtNoon) {
		t.Errorf("lost_at = %v, want the new loss's own time", rec.LostAt)
	}
}

func TestADismissThatGetsToALostShipFirstWinsOverItsResume(t *testing.T) {
	t.Parallel()
	r := newWakeRig(t, 0)
	pass, _ := r.running(t)
	sh := r.mustLaunch(t, func(q *launcher.Request) { q.Resources = []string{"phone"} })
	r.writeTranscript(t, sh)
	r.loses(t, pass, sh)
	hold := make(chan struct{})
	r.mu.Lock()
	r.hold, r.entered, r.once = hold, make(chan struct{}), sync.Once{}
	entered := r.entered
	r.mu.Unlock()
	release := sync.OnceFunc(func() { close(hold) })
	defer release()

	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { done <- r.post(t, "/api/ships/"+sh.Session+"/resume") }()
	select {
	case <-entered:
	case rec := <-done:
		t.Fatalf("POST resume = %d %s before it took the ship's resource, want it to be resuming", rec.Code, rec.Body)
	}
	if rec := r.post(t, "/api/ships/"+sh.Session+"/dismiss"); rec.Code != http.StatusOK {
		t.Fatalf("dismiss = %d %s", rec.Code, rec.Body)
	}
	release()

	if rec := <-done; rec.Code < 400 {
		t.Errorf("POST resume = %d %s after the Dismiss, want it refused", rec.Code, rec.Body)
	}
	if got, ok := r.listed(sh.Session); ok {
		t.Errorf("the dismissed ship is listed again: %+v", got)
	}
	r.wantNoRecord(t, sh, "after the Dismiss")
	if woken := r.eventsOf(t, sh.Session, "woken"); len(woken) != 0 {
		t.Errorf("woken outcomes = %v, want none", woken)
	}
}

func TestAResumeByAdmiralBotUnderAPIv1IsMarkedAsItsOwn(t *testing.T) {
	t.Parallel()
	r := newWakeRig(t, 0)
	pass, _ := r.running(t)
	sh := r.mustLaunch(t, nil)
	r.writeTranscript(t, sh)
	r.loses(t, pass, sh)
	h := (&server.Server{Modules: []server.Module{r.s}}).Handler()
	req := httptest.NewRequest("POST", "/api/v1/ships/"+sh.Session+"/resume", nil)
	rec := httptest.NewRecorder()

	h.ServeHTTP(rec, req.WithContext(actor.WithFleet(req.Context(), "work")))

	if rec.Code != http.StatusCreated {
		t.Fatalf("POST resume = %d %s, want 201", rec.Code, rec.Body)
	}
	if woken := r.eventsOf(t, sh.Session, "woken"); len(woken) != 1 || woken[0]["via"] != actor.Via {
		t.Errorf("woken outcomes = %v, want one by AdmiralBot", woken)
	}
}

func TestAResumedWokenStackShipIsStillAStackShip(t *testing.T) {
	t.Parallel()
	r := newWakeRig(t, 0)
	r.moored(t, 0)
	moored, ok := r.s.mooredRecord("saltpaw")
	if !ok {
		t.Fatal("no mooring")
	}
	stack := "https://github.com/acme/widgets/stack/3"
	moored.OrderID, moored.URL = stack, stack
	if err := moor.Write(r.home, moored); err != nil {
		t.Fatal(err)
	}
	r.s.mooredMu.Lock()
	r.s.mooredLoaded = false
	r.s.mooredMu.Unlock()
	pass, _ := r.running(t)
	sh, lerr := r.s.Wake(context.Background(), "saltpaw", "")
	if lerr != nil {
		t.Fatalf("Wake = %v", lerr)
	}
	r.writeTranscript(t, sh)
	r.loses(t, pass, sh)

	r.mustResume(t, sh.Session)

	if rec, _ := r.launchRecord(t, sh.Name); !rec.Stack || rec.OrderID != stack {
		t.Errorf("record after Resume: stack %v order %q, want the stack's", rec.Stack, rec.OrderID)
	}
}

func TestAResumedShipKeepsItsPRsAndWhichOfThemItReviews(t *testing.T) {
	t.Parallel()
	const own, theirs = "https://github.com/acme/widgets/pull/7", "https://github.com/acme/widgets/pull/8"
	r := newWakeRig(t, 0)
	pass, _ := r.running(t)
	sh := r.mustLaunch(t, nil)
	r.writeTranscript(t, sh)
	if err := r.s.setSessionOptions(context.Background(), sh.Session, map[string]string{"prs": own + "," + theirs, "reviewing": theirs}); err != nil {
		t.Fatal(err)
	}
	pass()
	r.loses(t, pass, sh)
	r.mustResume(t, sh.Session)
	pass()

	got, ok := r.listed(sh.Session)
	if !ok {
		t.Fatal("the resumed ship is not listed")
	}
	reviews := map[string]bool{}
	for _, pr := range got.PRs {
		reviews[pr.URL] = pr.Reviewing
	}
	if want := map[string]bool{own: false, theirs: true}; !maps.Equal(reviews, want) {
		t.Errorf("resumed ship's PRs (url: reviewing) = %v, want %v", reviews, want)
	}
}

func TestAResumedShipDoesNotTakeBackAPRItNoLongerCarries(t *testing.T) {
	t.Parallel()
	r := newWakeRig(t, 0)
	pass, _ := r.running(t)
	sh := r.mustLaunch(t, nil)
	r.writeTranscript(t, sh)
	for _, prs := range []string{"https://github.com/acme/widgets/pull/7", ""} {
		if err := r.s.setSessionOptions(context.Background(), sh.Session, map[string]string{"prs": prs}); err != nil {
			t.Fatal(err)
		}
		pass()
	}
	r.loses(t, pass, sh)
	r.mustResume(t, sh.Session)
	pass()

	got, ok := r.listed(sh.Session)
	if !ok {
		t.Fatal("the resumed ship is not listed")
	}
	if len(got.PRs) != 0 {
		t.Errorf("resumed ship's PRs = %v, want none", got.PRs)
	}
}
